// 传输队列拖放：同步捕获浏览器拖放对象，再遍历目录并核对两侧路径。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// DataTransfer 离开 drop 回调后不可读。内部拖动只在当前页面内交换一次性标识。
import type { FileEntry, SftpSide } from '../lib/sftp'
import type { QueueSource } from './uploadQueue'

type Direction = 'upload' | 'download'
type InternalDrag = { sessionId: string; side: SftpSide; paths: string[] }
export type PickedFolder = { name: string; kind: 'directory'; values(): AsyncIterable<PickedFolder | {kind:'file';getFile(): Promise<File>}> }
type NativeDrop = { entries: (FileSystemEntry | File | PickedFolder)[] }
type Drop = InternalDrag | NativeDrop
type Node = { relative: string; directory: boolean; size: number; source?: string; file?: File }
type Listed = Pick<FileEntry, 'name' | 'isDir' | 'size'> & { symlink?: boolean }
type Target = {
  sessionId: string; localPath: string; remotePath: string; signal: AbortSignal
  list: (side: SftpSide, path: string) => Promise<Listed[]>
  mkdir: (side: SftpSide, path: string) => Promise<void>
}
const mime = 'application/x-termdeck-transfer'
let current: (InternalDrag & { id: string }) | undefined

export function beginDrag(transfer: DataTransfer, sessionId: string, side: SftpSide, paths: string[]) {
  current = { sessionId, side, paths, id: crypto.randomUUID() }
  transfer.effectAllowed = 'copy'
  transfer.setData(mime, current.id)
}
export function endDrag() { current = undefined }
export function dragDirection(transfer: DataTransfer): Direction | null {
  if (transfer.types.includes(mime)) return current?.side === 'remote' ? 'download' : 'upload'
  return transfer.types.includes('Files') ? 'upload' : null
}
export function captureDrop(transfer: DataTransfer): Drop {
  if (transfer.types.includes(mime)) {
    const drag = current
    endDrag()
    if (!drag || drag.id !== transfer.getData(mime)) throw new Error('拖放来源已失效，请重新拖动')
    return drag
  }
  const items = Array.from(transfer.items ?? []).filter(item => item.kind === 'file')
  const entries = items.length ? items.map(item => {
    const result = item.webkitGetAsEntry?.() ?? item.getAsFile()
    if (!result) throw new Error('无法读取拖入的文件或目录')
    return result
  }) : Array.from(transfer.files)
  if (!entries.length) throw new Error('未找到可传输的文件或目录')
  return { entries }
}

function validate(name: string) {
  if (!name || name === '.' || name === '..' || /[\\/\x00-\x1f]/.test(name)) throw new Error('文件或目录名称无效')
}
function child(parent: string, name: string) {
  return parent === '.' || !parent ? name : `${parent.replace(/\/$/, '')}/${name}`
}
function validatePath(side: SftpSide, path: string) {
  if (path.startsWith('/') !== (side === 'remote')) throw new Error('文件路径无效')
  const parts = (side === 'remote' ? path.slice(1) : path).split('/')
  for (const part of parts) validate(part)
  if (side === 'local' && (path.includes(':') || parts[0].toLowerCase() === '.tmp')) throw new Error('本地路径越界或禁止访问')
}
function ensureCapacity(count: number, depth: number) {
  if (count > 10000 || depth > 64) throw new Error('单次拖放最多 10000 项、64 层目录，请分批拖入')
}

async function nativeNodes(drop: NativeDrop, signal: AbortSignal) {
  const nodes: Node[] = []
  async function visit(entry: FileSystemEntry | File | PickedFolder, parent: string, depth: number) {
    signal.throwIfAborted()
    ensureCapacity(nodes.length + 1, depth)
    validate(entry.name)
    const relative = child(parent, entry.name)
    if ('kind' in entry) {
      nodes.push({ relative, directory: true, size: 0 })
      for await (const sub of entry.values()) {
        signal.throwIfAborted()
        await visit(sub.kind === 'file' ? await sub.getFile() : sub, relative, depth + 1)
      }
      return
    }
    if ('isDirectory' in entry && entry.isDirectory) {
      nodes.push({ relative, directory: true, size: 0 })
      const reader = (entry as FileSystemDirectoryEntry).createReader()
      // Chromium may return only 100 entries in a batch. Empty signals end of directory.
      for (;;) {
        signal.throwIfAborted()
        const batch = await new Promise<FileSystemEntry[]>((resolve, reject) => reader.readEntries(resolve, reject))
        if (!batch.length) return
        for (const sub of batch) await visit(sub, relative, depth + 1)
      }
    }
    const file = 'isFile' in entry
      ? await new Promise<File>((resolve, reject) => (entry as FileSystemFileEntry).file(resolve, reject))
      : entry
    if (file.name !== entry.name) throw new Error('拖入的文件已改变，请重新拖动')
    // Without the directory entry API some browsers expose unreadable folders as zero-byte files.
    if (!file.size && !('isFile' in entry)) await file.slice(0, 1).arrayBuffer()
    nodes.push({ relative, directory: false, size: file.size, file })
  }
  for (const entry of drop.entries) await visit(entry, '', 0)
  return nodes
}

async function siteNodes(drop: InternalDrag, target: Target) {
  if (drop.sessionId !== target.sessionId) throw new Error('请将文件拖入同一会话的传输队列')
  const nodes: Node[] = []
  const parents = new Map<string, Map<string, Listed>>()
  const visit = async (source: string, row: Listed, parent: string, depth: number) => {
    target.signal.throwIfAborted()
    ensureCapacity(nodes.length + 1, depth)
    validate(row.name)
    if (row.symlink) throw new Error(`不支持拖放符号链接：${row.name}`)
    const relative = child(parent, row.name)
    nodes.push({ relative, directory: row.isDir, source, size: row.size })
    if (row.isDir) {
      const children = await target.list(drop.side, source)
      for (const item of children) await visit(child(source, item.name), item, relative, depth + 1)
    }
  }
  for (const source of drop.paths) {
    target.signal.throwIfAborted()
    validatePath(drop.side, source)
    const index = source.lastIndexOf('/')
    const dir = index < 0 ? '.' : source.slice(0, index) || '/'
    if (!parents.has(dir)) parents.set(dir, new Map((await target.list(drop.side, dir)).map(item => [item.name, item])))
    const row = parents.get(dir)!.get(source.slice(index + 1))
    if (!row) throw new Error('文件已不存在，请刷新列表')
    await visit(source, row, '', 0)
  }
  return nodes
}

export async function prepareDrop(drop: Drop, target: Target, preview = false) {
  const side: SftpSide = 'side' in drop && drop.side === 'remote' ? 'local' : 'remote'
  const base = side === 'remote' ? target.remotePath : target.localPath
  if (base !== (side === 'remote' ? '/' : '.')) validatePath(side, base)
  const nodes = 'entries' in drop ? await nativeNodes(drop, target.signal) : await siteNodes(drop, target)
  const destinations = new Set<string>()
  const folders: string[] = []
  const listings = new Map<string, Map<string, Listed>>()
  const sources: QueueSource[] = []
  // Check the entire batch before creating directories, including conflicts between dragged roots.
  for (const item of nodes) {
    target.signal.throwIfAborted()
    const path = child(base, item.relative)
    validatePath(side, path)
    const index = path.lastIndexOf('/')
    const name = path.slice(index + 1)
    const parent = index < 0 ? '.' : path.slice(0, index) || '/'
    const key = side === 'local' ? path.toLowerCase() : path
    if (destinations.has(key)) throw new Error(`拖入的目标路径重复：${path}`)
    destinations.add(key)
    if (!listings.has(parent)) listings.set(parent, new Map((await target.list(side, parent)).map(row => [row.name, row])))
    const existing = listings.get(parent)!.get(name)
    if (existing && (!item.directory || !existing.isDir || existing.symlink)) throw new Error(`目标已存在，未覆盖 ${path}`)
    if (item.directory) {
      if (!existing) { folders.push(path); listings.set(path, new Map()) }
    } else {
      sources.push({ name, sessionId: target.sessionId, direction: side === 'local' ? 'download' : 'upload',
        localPath: side === 'local' ? path : item.source ?? item.relative,
        remotePath: side === 'remote' ? path : item.source!, size: item.size, file: item.file })
    }
  }
  if (!preview) for (const path of folders) {
    target.signal.throwIfAborted()
    await target.mkdir(side, path)
  }
  target.signal.throwIfAborted()
  return { side, sources, folders }
}
