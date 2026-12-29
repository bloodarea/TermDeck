// SFTP 双栏和上传队列共用的会话调度入口。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 折叠队列、切换视图或同一会话多窗格都不得重新提交任务。
import { useCallback, useEffect, useSyncExternalStore } from 'react'
import { errorMessage } from '../lib/api'
import { sftpApi } from '../lib/sftp'
import { onSessionSftpStoreDispose, useSftpContext, type SftpEntry, type SftpSide, type SftpStore } from './sftpStore'
import { UploadQueue, isActive, uploadBlocks, type QueueSource } from './uploadQueue'
import { bindNativeTargets, chooseDirectory, saveNativeDownload } from './nativeDownload'
import { prepareDrop } from './dropModel'

const queues = new WeakMap<SftpStore, UploadQueue>()
function queueFor(store: SftpStore) {
  const cached = queues.get(store)
  if (cached) return cached
  const queue = new UploadQueue({
    async run(source, clientUploadId, signal, onProgress) {
      const { sessionId, direction, localPath, remotePath, file } = source
      if (!sessionId || sessionId !== store.getState().sessionId) throw new Error('请先选择 SSH 会话')
      if (source.nativeFolder) {
        await saveNativeDownload(source, signal, onProgress)
        return { transferId: clientUploadId }
      }
      if (file) {
        const result = await uploadBlocks(sftpApi, source, clientUploadId, signal, onProgress)
        if (store.getState().sessionId === sessionId) void store.getState().refresh('remote')
        return result
      }
      return sftpApi.createTransfer({ sessionId, direction, localPath, remotePath, overwrite: false })
    },
    controlUpload: sftpApi.controlUpload,
    listUploads: sftpApi.listUploads,
    async control(id, kind) {
      const session = store.getState().sessionId
      try {
        const task = await (kind === 'pause' ? sftpApi.pauseTransfer(id) : sftpApi.resumeTransfer(id))
        if (store.getState().sessionId === session) store.getState().applyProgress(task, session)
      } catch (error) {
        if (store.getState().sessionId === session) store.setState({transferError: errorMessage(error)})
      }
    },
    cancel(id) { void store.getState().cancelTransfer(id).catch(() => { /* store publishes the error */ }) },
    refresh() { void store.getState().refreshTransfers() },
  })
  onSessionSftpStoreDispose(store, () => queue.dispose())
  queues.set(store, queue)
  return queue
}

export function useTransferQueueSnapshot(store: SftpStore) {
  const queue = queueFor(store)
  return useSyncExternalStore(queue.subscribe, queue.getSnapshot, queue.getSnapshot)
}

export function transferQueueFor(store: SftpStore) { return queueFor(store) }

export function clearTransferHistory(store: SftpStore, queue: UploadQueue, kind: 'failed' | 'done') {
  const state = store.getState()
  if (kind === 'done') state.clearDone()
  else store.setState({ transfers: state.transfers.filter(task => task.state !== 'failed' && task.state !== 'canceled') })
  queue.clear(kind)
}

export function removeTransferRecords(store: SftpStore, queue: UploadQueue, ids: string[]) {
  const selected = new Set(ids)
  const removedServerIds = new Set(queue.getSnapshot().tasks.filter(task => selected.has(task.id)).map(task => task.transferId))
  if (removedServerIds.size) {
    const state = store.getState()
    const transfers = state.transfers.filter(task => !removedServerIds.has(task.transferId) && !selected.has(task.transferId))
    if (transfers.length !== state.transfers.length) store.setState({ transfers })
  }
  queue.remove(ids)
}

export function useTransferQueue() {
  const store = useSftpContext()
  const queue = queueFor(store)
  const { tasks, processing } = useSyncExternalStore(queue.subscribe, queue.getSnapshot, queue.getSnapshot)
  const active = tasks.filter(task => isActive(task.state))
  const needsRefresh = active.some(task => !task.pending && !task.sending && !task.receiving && task.state !== 'paused')
  const session = store(state => state.sessionId)
  useEffect(() => {
    if (!session) return
    let live = true
    void sftpApi.listUploads(session).then(({uploads}) => {
      if (live && session === store.getState().sessionId) queue.restore((uploads ?? []).filter(item => item.sessionId === session))
    }).catch(error => { if (live) store.setState({transferError: errorMessage(error)}) })
    return () => { live = false }
  }, [store, queue, session])
  useEffect(() => {
    queue.reconcile(store.getState().transfers)
    const unsubscribe = store.subscribe((state, previous) => {
      if (state.sessionId !== previous.sessionId) queue.dispose()
      if (state.transfers !== previous.transfers) queue.reconcile(state.transfers)
    })
    return () => {
      unsubscribe()
      // Session retain/release is deferred in the store for StrictMode re-mounts.
      queueMicrotask(() => { if (!store.getState().sessionId) queue.dispose() })
    }
  }, [queue, store])
  useEffect(() => {
    if (!needsRefresh) return
    let busy = false
    const timer = window.setInterval(async () => {
      if (busy) return
      busy = true
      try { await store.getState().refreshTransfers() } finally { busy = false }
    }, 2000)
    return () => window.clearInterval(timer)
  }, [needsRefresh, store])
  const transfer = useCallback(async (source: Parameters<typeof prepareDrop>[0]) => {
    const { sessionId, localPath, remotePath, detached } = store.getState()
    if (!sessionId || detached) throw new Error('远程站点未连接')
    const controller = new AbortController()
    const unsubscribe = store.subscribe(state => {
      if (state.sessionId !== sessionId || state.detached) controller.abort()
    })
    try {
      const plan = await prepareDrop(source, { sessionId, localPath, remotePath, signal: controller.signal,
        list: async (side, path) => (await sftpApi.list(side, sessionId, path, controller.signal)).entries ?? [],
        mkdir: (side, path) => sftpApi.mkdir(side, sessionId, path) })
      controller.signal.throwIfAborted()
      if (plan.sources.length) {
        store.setState({transferPanelOpen:true})
        queue.enqueue(plan.sources)
      }
      if (plan.folders.length) await store.getState().refresh(plan.side)
    } finally { unsubscribe() }
  }, [store, queue])
  const enqueueEntries = useCallback((side: SftpSide, entries: SftpEntry[]) =>
    transfer({ side, sessionId: store.getState().sessionId, paths: entries.map(e => e.path) }), [store, transfer])
  const enqueueSources = useCallback((sources: QueueSource[]) => {
    const { sessionId, detached } = store.getState()
    if (!sessionId || detached || sources.some(item => item.sessionId !== sessionId)) throw new Error('会话已切换，请重新拖放')
    if (sources.length) queue.enqueue(sources)
  }, [store, queue])
  const downloadNative = useCallback(async (entries: SftpEntry[]) => {
    const { sessionId, detached } = store.getState()
    if (!sessionId || detached) throw new Error('远程站点未连接')
    const paths = entries.map(entry => entry.path)
    if (!paths.length) throw new Error('请选择远程文件或文件夹')
    const controller = new AbortController()
    const unsubscribe = store.subscribe(state => {
      if (state.sessionId !== sessionId || state.detached) controller.abort()
    })
    try {
      const folder = await chooseDirectory()
      if (!folder || controller.signal.aborted) return
      const { sources, folders } = await prepareDrop({ side: 'remote', sessionId, paths }, {
        sessionId, signal: controller.signal, localPath: '.', remotePath: '/',
        list: async (side, path) => side === 'local' ? [] : (await sftpApi.list('remote', sessionId, path, controller.signal)).entries ?? [],
        mkdir: async () => {},
      })
      const bound = await bindNativeTargets(folder, folders, sources, controller.signal)
      if (!controller.signal.aborted && bound.length) {
        store.setState({ transferPanelOpen: true })
        enqueueSources(bound)
      }
    } catch (error) {
      if (!controller.signal.aborted) throw error
    } finally { unsubscribe() }
  }, [store, enqueueSources])
  const clear = useCallback((kind: 'failed' | 'done') => clearTransferHistory(store, queue, kind), [store, queue])
  const remove = useCallback((ids: string[]) => removeTransferRecords(store, queue, ids), [store, queue])
  return {
    downloadNative,
    tasks, processing, enqueueEntries, transfer, enqueueSources, activeCount: active.length,
    pause: queue.pause, resume: queue.resume,
    pendingBytes: active.reduce((total, task) => total + Math.max(0, task.totalBytes - task.doneBytes), 0),
    toggleProcessing: queue.toggleProcessing, stopAll: queue.stopAll, cancel: queue.cancel,
    retry: queue.retry, setPriority: queue.setPriority, clear, remove, repeat: queue.repeat,
  }
}
export type TransferQueue = ReturnType<typeof useTransferQueue>
