// SFTP 双栏、文件操作及真实后端传输状态；可注入 API 独立测试。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 切换会话和导航以代次隔离旧响应；任务仅由 REST/WS 更新，不模拟进度。
import { create } from 'zustand'
import { createContext, useContext } from 'react'
import { ApiError, errorMessage } from '../lib/api'
import { sftpApi, type SftpApi, type FileEntry, type TransferRecord, type TransferProgress, type TransferInput, type DeleteResult, type SftpSide } from '../lib/sftp'
import { terminalSocket } from '../lib/terminalSocket'
export type { SftpSide } from '../lib/sftp'
export type SftpEntry = { name: string; path: string; type: 'folder' | 'file' | 'link'; size: number; modified: string; perms: string; owner?: string; group?: string }
export type TransferTask = TransferRecord & { id: string; name: string; progress: number; status: TransferRecord['state'] }
export type SftpDialogKind = 'new-folder' | 'new-file' | 'rename' | 'delete' | 'perms' | 'properties' | 'edit'
export type SftpDialogRequest = { id: number; kind: SftpDialogKind; side: SftpSide; entry: SftpEntry | null; sessionId: string; path: string }
export interface SftpState {
  sessionId: string; localPath: string; remotePath: string
  localEntries: SftpEntry[]; remoteEntries: SftpEntry[]
  loading: Record<SftpSide, boolean>; errors: Record<SftpSide, string | null>; transferError: string | null
  clipboard: { side: SftpSide; entry: SftpEntry; sessionId: string } | null
  transfers: TransferTask[]; transferPanelOpen: boolean; dialog: SftpDialogRequest | null
  compare: boolean; anchors: Record<SftpSide, string> | null
  transferPreviewOpen: boolean
  enqueue?: (side: SftpSide, entries: SftpEntry[]) => void
  detached: boolean
  detach: () => void
  initialize: (sessionId: string) => Promise<void>
  refresh: (side: SftpSide) => Promise<void>; navigate: (side: SftpSide, path: string) => Promise<void>
  createFolder: (side: SftpSide, name: string) => Promise<void>; createFile: (side: SftpSide, name: string) => Promise<void>
  rename: (side: SftpSide, oldName: string, newName: string) => Promise<void>
  remove: (side: SftpSide, name: string, recursive: boolean) => Promise<DeleteResult>
  setPerms: (side: SftpSide, name: string, perms: string) => Promise<void>
  read: (side: SftpSide, path: string) => Promise<string>; write: (side: SftpSide, path: string, content: string) => Promise<void>
  properties: (side: SftpSide, entry: SftpEntry) => Promise<SftpEntry>
  copy: (side: SftpSide, entry: SftpEntry) => void; paste: (side: SftpSide) => Promise<void>
  upload: (entry: SftpEntry) => Promise<void>; download: (entry: SftpEntry) => Promise<void>
  cancelTransfer: (id: string) => Promise<void>; refreshTransfers: () => Promise<void>
  applyProgress: (progress: TransferProgress, sessionId?: string) => void
  clearDone: () => void; toggleTransferPanel: () => void; closeTransferPanel: () => void
  openDialog: (kind: SftpDialogKind, side: SftpSide, entry?: SftpEntry | null) => void; closeDialog: () => void
}
export function localPath(path: string): string {
  if (path.startsWith('/') || path.includes('\\') || /^[A-Za-z]:/.test(path) || /[\u0000-\u001f]/.test(path)) throw new Error('本地路径必须相对于服务端本地根目录')
  const parts = path.split('/').filter((part) => part && part !== '.')
  if (parts.includes('..')) throw new Error('本地路径不能越过根目录')
  return parts.join('/') || '.'
}
export const joinPath = (path: string, name: string) => path.startsWith('/') ? `${path.replace(/\/$/, '')}/${name}` : localPath(`${localPath(path)}/${name}`)
export const parentPath = (path: string) => path.startsWith('/') ? path.replace(/\/+$/, '').replace(/\/[^/]*$/, '') || '/' : localPath(path).split('/').slice(0, -1).join('/') || '.'
export function sftpNameError(name: string, entries: SftpEntry[], oldName?: string): string | null {
  const value = name.trim()
  if (!value) return '名称不能为空'
  if (value === '.' || value === '..' || /[\\/\u0000-\u001f]/.test(value)) return '名称不能为 . 或 ..，也不能包含路径分隔符或控制字符'
  if (entries.some((entry) => entry.name === value && entry.name !== oldName)) return '同名文件或文件夹已存在'
  return null
}
export const fromEntry = (entry: FileEntry): SftpEntry => ({ name: entry.name, path: entry.path, type: entry.symlink ? 'link' : entry.isDir ? 'folder' : 'file', size: entry.size, modified: entry.modTime, perms: entry.mode, owner: entry.owner, group: entry.group })
const asTask = (record: TransferRecord): TransferTask => ({ ...record, id: record.transferId, name: (record.remotePath || record.localPath || record.transferId).split('/').pop() || record.transferId, progress: record.totalBytes > 0 ? Math.min(100, Math.floor(record.doneBytes / record.totalBytes * 100)) : record.state === 'done' ? 100 : 0, status: record.state })
export function mergeTransfer(tasks: TransferTask[], progress: TransferProgress | TransferRecord): TransferTask[] {
  const previous = tasks.find((task) => task.transferId === progress.transferId)
  if (previous?.state === 'done' && progress.state !== 'done') return tasks
  const next = asTask({ ...previous, ...progress, error: progress.error })
  return previous ? tasks.map((task) => task.transferId === progress.transferId ? next : task) : [...tasks, next]
}
export function createSftpStore(client: SftpApi = sftpApi) {
  let sequence = 0; let epoch = 0; let transferRevision = 0; let transferRequest = 0
  const requests = { local: 0, remote: 0 }
  const taskRevisions = new Map<string, number>()
  return create<SftpState>((set, get) => {
    const currentPath = (side: SftpSide) => side === 'local' ? get().localPath : get().remotePath
    const sidePath = (side: SftpSide, path: string) => side === 'local' ? localPath(path) : path
    const entryPath = (side: SftpSide, name: string) => sidePath(side, (side === 'local' ? get().localEntries : get().remoteEntries).find((entry) => entry.name === name)?.path ?? joinPath(currentPath(side), name))
    const requireSession = () => { if (!get().sessionId) throw new Error('请先选择 SSH 会话'); return get().sessionId }
    const mutate = async (side: SftpSide, action: (sessionId: string) => Promise<unknown>) => {
      const owner = requireSession(); await action(owner)
      if (owner === get().sessionId) await get().refresh(side)
    }
    const transfer = async (direction: 'upload' | 'download', entry: SftpEntry) => {
      if (get().detached) throw new Error('远程站点未连接')
      if (get().enqueue) return get().enqueue!(direction === 'upload' ? 'local' : 'remote', [entry])
      const owner = epoch
      set({ transferError: null, transferPanelOpen: true })
      try {
        const sessionId = requireSession()
        if (entry.type === 'folder') throw new Error('传输任务仅支持文件；目录请逐个选择文件传输')
        const input: TransferInput = { sessionId, direction, localPath: localPath(direction === 'upload' ? entry.path : joinPath(get().localPath, entry.name)), remotePath: direction === 'download' ? entry.path : joinPath(get().remotePath, entry.name), overwrite: false }
        const result = await client.createTransfer(input)
        if (owner !== epoch) return
        taskRevisions.set(result.transferId, ++transferRevision)
        const old = get().transfers.find((task) => task.transferId === result.transferId)
        set({ transferError: null, transfers: mergeTransfer(get().transfers, { ...input, ...result, doneBytes: old?.doneBytes ?? 0, totalBytes: old?.totalBytes ?? entry.size, state: old?.state ?? result.state }) })
      } catch (error) { if (owner === epoch) set({ transferError: errorMessage(error), transferPanelOpen: true }); throw error }
    }
    return {
      sessionId: '', localPath: '.', remotePath: '/', localEntries: [], remoteEntries: [],
      loading: { local: false, remote: false }, errors: { local: null, remote: null }, transferError: null,
      clipboard: null, transfers: [], transferPanelOpen: true, transferPreviewOpen: false, dialog: null, detached: false, compare: false, anchors: null,
      detach: () => {
        ++requests.remote
        set({ detached: true, remoteEntries: [], clipboard: null, dialog: null, compare: false, anchors: null, transferPreviewOpen: false, loading: { ...get().loading, remote: false }, errors: { ...get().errors, remote: null } })
      },
      initialize: async (sessionId) => {
        if (get().sessionId === sessionId) return
        ++epoch; ++requests.local; ++requests.remote; ++transferRevision; taskRevisions.clear()
        set({ sessionId, detached: false, localPath: '.', remotePath: '/', localEntries: [], remoteEntries: [], transfers: [], clipboard: null, dialog: null, compare: false, anchors: null, transferPreviewOpen: false, errors: { local: null, remote: null }, transferError: null, loading: { local: false, remote: false } })
        if (sessionId) await Promise.all([get().refresh('local'), get().refresh('remote'), get().refreshTransfers()])
      },
      refresh: async (side) => get().navigate(side, currentPath(side)),
      navigate: async (side, path) => {
        if (side === 'remote' && get().detached) return
        const owner = epoch; const request = ++requests[side]
        set({ loading: { ...get().loading, [side]: true }, errors: { ...get().errors, [side]: null } })
        try {
          path = sidePath(side, path)
          const result = await client.list(side, requireSession(), path)
          if (owner !== epoch || request !== requests[side]) return
          set({ [side === 'local' ? 'localPath' : 'remotePath']: sidePath(side, result.path), [side === 'local' ? 'localEntries' : 'remoteEntries']: (result.entries ?? []).map((entry) => fromEntry({ ...entry, path: sidePath(side, entry.path) })) })
        } catch (error) {
          if (owner === epoch && request === requests[side]) set({ errors: { ...get().errors, [side]: errorMessage(error) } })
        } finally { if (owner === epoch && request === requests[side]) set({ loading: { ...get().loading, [side]: false } }) }
      },
      createFolder: (side, name) => mutate(side, (id) => client.mkdir(side, id, joinPath(currentPath(side), name.trim()))),
      createFile: (side, name) => mutate(side, (id) => client.write(side, id, joinPath(currentPath(side), name.trim()), '')),
      rename: (side, name, next) => mutate(side, (id) => client.rename(side, id, entryPath(side, name), joinPath(currentPath(side), next.trim()))),
      remove: async (side, name, recursive) => {
        let result!: DeleteResult
        try { await mutate(side, async (id) => { result = await client.delete(side, id, [entryPath(side, name)], recursive) }) }
        catch (error) { if (error instanceof ApiError && error.status === 409) throw new Error(`${error.message}；如需删除非空目录，请勾选递归删除后重试`); throw error }
        if (result.failed?.length) throw new Error(`已删除 ${result.deleted} 项；${result.failed.map((item) => `${item.path}: ${item.error}`).join('；')}`)
        return result
      },
      setPerms: (side, name, perms) => mutate(side, (id) => client.chmod(side, id, entryPath(side, name), perms.padStart(4, '0'))),
      read: async (side, path) => (await client.read(side, requireSession(), sidePath(side, path))).content,
      write: (side, path, content) => mutate(side, (id) => client.write(side, id, sidePath(side, path), content)),
      properties: async (side, entry) => {
        const owner = requireSession(); const result = await client.list(side, owner, currentPath(side))
        const found = result.entries.find((item) => sidePath(side, item.path) === sidePath(side, entry.path))
        if (!found) throw new Error('文件已不存在，请刷新列表')
        return fromEntry({ ...found, path: sidePath(side, found.path) })
      },
      copy: (side, entry) => set({ clipboard: { side, entry: { ...entry }, sessionId: get().sessionId } }),
      paste: async (side) => {
        const clip = get().clipboard
        if (!clip) return
        if (clip.sessionId !== get().sessionId) throw new Error('会话已切换，请重新复制')
        if (side !== clip.side) return side === 'remote' ? get().upload(clip.entry) : get().download(clip.entry)
        const entries = side === 'local' ? get().localEntries : get().remoteEntries
        let name = clip.entry.name; let suffix = 1
        while (entries.some((entry) => entry.name === name)) name = `${clip.entry.name} (副本${suffix++ === 1 ? '' : ` ${suffix - 1}`})`
        await mutate(side, (id) => client.copy(side, id, sidePath(side, clip.entry.path), joinPath(currentPath(side), name), clip.entry.type === 'folder'))
      },
      upload: (entry) => transfer('upload', entry), download: (entry) => transfer('download', entry),
      refreshTransfers: async () => {
        const owner = epoch; const revision = transferRevision; const request = ++transferRequest
        try {
          if (!get().sessionId) return
          const result = await client.listTransfers(get().sessionId)
          if (owner !== epoch || request !== transferRequest) return
          const previous = get().transfers
          let tasks = (result.transfers ?? []).map(asTask)
          if (revision !== transferRevision) for (const task of previous) if ((taskRevisions.get(task.transferId) ?? 0) > revision) tasks = mergeTransfer(tasks, task)
          set({ transfers: tasks, transferError: null })
          for (const task of tasks) if (task.state === 'done' && previous.find((item) => item.transferId === task.transferId)?.state !== 'done') void get().refresh(task.direction === 'upload' ? 'remote' : 'local')
        } catch (error) { if (owner === epoch && request === transferRequest) set({ transferError: errorMessage(error) }) }
      },
      applyProgress: (progress, sessionId) => {
        if (!get().sessionId || (sessionId && sessionId !== get().sessionId)) return
        // Global events without sessionId must be reconciled against the scoped REST list.
        const previous = get().transfers.find((task) => task.transferId === progress.transferId)
        if (!previous && !sessionId) { void get().refreshTransfers(); return }
        taskRevisions.set(progress.transferId, ++transferRevision)
        set({ transfers: mergeTransfer(get().transfers, progress) })
        if (progress.state === 'done' && previous?.state !== 'done') void get().refresh((progress.direction ?? previous?.direction) === 'upload' ? 'remote' : 'local')
      },
      cancelTransfer: async (id) => {
        const owner = epoch
        try {
          const result = await client.cancelTransfer(id)
          if (owner !== epoch) return
          const task = get().transfers.find((item) => item.transferId === id)
          if (task) { taskRevisions.set(id, ++transferRevision); set({ transfers: mergeTransfer(get().transfers, { ...task, state: result.state }), transferError: null }) }
        } catch (error) { if (owner === epoch) set({ transferError: errorMessage(error) }); throw error }
      },
      clearDone: () => set({ transfers: get().transfers.filter((task) => task.state !== 'done') }),
      toggleTransferPanel: () => { set({ transferPanelOpen: !get().transferPanelOpen }); if (get().transferPanelOpen) void get().refreshTransfers() },
      closeTransferPanel: () => set({ transferPanelOpen: false }),
      openDialog: (kind, side, entry = null) => {
        if (entry?.name === '..' || (['rename', 'delete', 'perms', 'properties', 'edit'].includes(kind) && !entry)) return
        set({ dialog: { id: ++sequence, kind, side, entry, sessionId: get().sessionId, path: currentPath(side) } })
      },
      closeDialog: () => set({ dialog: null }),
    }
  })
}
// Legacy toolbar selectors read the active session snapshot; all mutations stay in its owned store.
export const useSftpStore = createSftpStore()
export type SftpStore = ReturnType<typeof createSftpStore>
export const SftpStoreContext = createContext<SftpStore | null>(null)
export const useSftpContext = () => useContext(SftpStoreContext) ?? useSftpStore
const sessionStores = new Map<string, SftpStore>()
const sessionReferences = new Map<string, number>()
const storeCleanups = new WeakMap<SftpStore, Set<() => void>>()
let activeStore: SftpStore | null = null
let stopMirror: (() => void) | undefined
export function getSessionSftpStore(sessionId: string): SftpStore {
  let store = sessionStores.get(sessionId)
  if (!store) { store = createSftpStore(); sessionStores.set(sessionId, store) }
  return store
}
export function onSessionSftpStoreDispose(store: SftpStore, cleanup: () => void) {
  const callbacks = storeCleanups.get(store) ?? new Set<() => void>()
  callbacks.add(cleanup)
  storeCleanups.set(store, callbacks)
  return () => { callbacks.delete(cleanup) }
}
export function retainSessionSftpStore(sessionId: string) {
  sessionReferences.set(sessionId, (sessionReferences.get(sessionId) ?? 0) + 1)
  return () => {
    const count = (sessionReferences.get(sessionId) ?? 1) - 1
    if (count > 0) { sessionReferences.set(sessionId, count); return }
    sessionReferences.delete(sessionId)
    // React strict-effects replay may immediately retain the same instance again.
    queueMicrotask(() => {
      if (sessionReferences.has(sessionId)) return
      const store = sessionStores.get(sessionId)
      if (store) {
        storeCleanups.get(store)?.forEach(cleanup => cleanup())
        storeCleanups.delete(store)
        void store.getState().initialize('')
      }
      if (activeStore === store) { stopMirror?.(); stopMirror = undefined; activeStore = null; useSftpStore.setState(createSftpStore().getState()) }
      sessionStores.delete(sessionId)
    })
  }
}
export function activateSftpStore(store: SftpStore) {
  if (activeStore === store) return
  stopMirror?.(); activeStore = store
  useSftpStore.setState(store.getState())
  stopMirror = store.subscribe((state) => useSftpStore.setState(state))
}
const unsubscribe = terminalSocket.subscribeGlobal((message) => {
  if (message.type !== 'transfer.progress') return
  const progress = message.payload as TransferProgress
  if (!progress || typeof progress.transferId !== 'string' || !['queued', 'running', 'paused', 'done', 'failed', 'canceled'].includes(progress.state) || !Number.isFinite(progress.doneBytes) || !Number.isFinite(progress.totalBytes) || progress.doneBytes < 0 || progress.totalBytes < 0) return
  for (const store of sessionStores.values()) store.getState().applyProgress(progress, message.sessionId)
})
if (import.meta.hot) import.meta.hot.dispose(() => { unsubscribe(); stopMirror?.() })
