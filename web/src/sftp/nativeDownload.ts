// 将 SFTP 清单保存到用户授权的本机目录，文件内容以流方式写入。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 目录句柄只保存在当前队列中，不能把浏览器显示名称交给服务端当作路径。
import type { QueueSource } from './uploadQueue'

type Picker = { showDirectoryPicker?: (options: { mode: 'readwrite' }) => Promise<FileSystemDirectoryHandle> }
export async function chooseDirectory(host: Picker = window as Picker) {
  if (!host.showDirectoryPicker) throw new Error('当前浏览器不支持选择保存目录，请使用参数化下载或拖到传输队列')
  try { return await host.showDirectoryPicker({ mode: 'readwrite' }) }
  catch (error) {
    if ((error as DOMException).name === 'AbortError') return
    throw error
  }
}
function split(path: string) {
  const parts = path.split('/')
  if (parts.some(part => !part || part === '.' || part === '..' || /[\\:\x00-\x1f]/.test(part))) throw new Error('文件或目录名称无效')
  const name = parts.pop()!
  return { parent: parts.join('/'), name }
}
function conflict(path: string): never { throw new Error(`目标已存在，未覆盖 ${path}`) }
async function requireMissing(parent: FileSystemDirectoryHandle, name: string, path: string) {
  try { await parent.getFileHandle(name) }
  catch (error) {
    if ((error as DOMException).name === 'NotFoundError') return
    if ((error as DOMException).name === 'TypeMismatchError') conflict(path)
    throw error
  }
  conflict(path)
}

// The caller passes the validated parent-first remote plan with a virtual empty destination.
export async function bindNativeTargets(root: FileSystemDirectoryHandle, folders: string[], sources: QueueSource[], signal: AbortSignal) {
  const directories = new Map<string, FileSystemDirectoryHandle>([['', root]])
  for (const path of folders) {
    signal.throwIfAborted()
    const { parent, name } = split(path)
    const dir = directories.get(parent)
    if (!dir) continue
    try { directories.set(path, await dir.getDirectoryHandle(name)) }
    catch (error) {
      if ((error as DOMException).name === 'TypeMismatchError') conflict(path)
      if ((error as DOMException).name !== 'NotFoundError') throw error
    }
  }
  for (const source of sources) {
    signal.throwIfAborted()
    const { parent, name } = split(source.localPath)
    if (source.direction !== 'download' || source.name !== name) throw new Error('文件路径无效')
    const dir = directories.get(parent)
    if (dir) await requireMissing(dir, name, source.localPath)
  }
  for (const path of folders) {
    signal.throwIfAborted()
    if (directories.has(path)) continue
    const { parent, name } = split(path)
    directories.set(path, await directories.get(parent)!.getDirectoryHandle(name, { create: true }))
  }
  signal.throwIfAborted()
  return sources.map(source => {
    const nativeFolder = directories.get(split(source.localPath).parent)
    if (!nativeFolder) throw new Error('找不到保存目录')
    return { ...source, nativeFolder, localPath: `${root.name}/${source.localPath}` }
  })
}

export async function saveNativeDownload(source: QueueSource, signal: AbortSignal, progress: (n: number) => void, request = fetch) {
  const { sessionId, remotePath, nativeFolder: folder, name, localPath, size } = source
  if (!folder || source.direction !== 'download' || split(name).name !== name || !Number.isSafeInteger(size) || size < 0) throw new Error('下载参数无效')
  const url = `/api/sessions/${encodeURIComponent(sessionId)}/sftp/download?path=${encodeURIComponent(remotePath)}`
  signal.throwIfAborted()
  await requireMissing(folder, name, localPath)
  const response = await request(url, { signal, credentials: 'same-origin', cache: 'no-store', redirect: 'error' })
  if (response.status !== 200 || !response.body || response.headers.get('Content-Length') !== String(size)) {
    await response.body?.cancel()
    throw new Error(response.ok ? '远程文件大小已改变，请刷新后重试' : `下载失败（HTTP ${response.status}）`)
  }
  const reader = response.body.getReader()
  let file: FileSystemFileHandle | undefined, blank: File | undefined, writer: FileSystemWritableFileStream | undefined
  try {
    // Serialize the check and reservation across same-origin tabs, even when they share a directory.
    const reserve = async () => {
      await requireMissing(folder, name, localPath)
      signal.throwIfAborted()
      file = await folder.getFileHandle(name, { create: true })
      const initial = await file.getFile()
      if (initial.size) conflict(localPath)
      blank = initial
      writer = await file.createWritable()
    }
    if (globalThis.navigator?.locks) await navigator.locks.request('termdeck-native-save', { signal }, reserve)
    else await reserve()
    let written = 0
    for (;;) {
      signal.throwIfAborted()
      const { value, done } = await reader.read()
      if (done) break
      if (written + value.byteLength > size) throw new Error('远程文件大小已改变，请刷新后重试')
      await writer!.write(value)
      written += value.byteLength
      progress(written)
    }
    if (written !== size) throw new Error('下载不完整，请重试')
    const current = await file!.getFile()
    if (current.size || current.lastModified !== blank!.lastModified) conflict(localPath)
    signal.throwIfAborted()
    await writer!.close()
  } catch (error) {
    await reader.cancel().catch(() => {})
    await writer?.abort().catch(() => {})
    if (file && blank) {
      try {
        const current = await folder.getFileHandle(name)
        const info = await current.getFile()
        if (!info.size && info.lastModified === blank.lastModified && await file.isSameEntry(current)) await folder.removeEntry(name)
      } catch { /* best-effort cleanup of an empty reservation */ }
    }
    throw error
  }
}
