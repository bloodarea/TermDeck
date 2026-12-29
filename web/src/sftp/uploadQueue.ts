// SFTP 会话级调度器，合并浏览器发送进度和服务端传输记录。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 路径入队时冻结；只按唯一 ID 合并，同名不同任务不能互相覆盖。
import type { TransferTask } from './sftpStore'
import type { TransferState, UploadCheckpoint, UploadAck, SftpApi } from '../lib/sftp'
import { nextTransferSpeed, type TransferSpeedSample } from './transferSpeed.ts'

export type QueueTask = TransferTask & { priority?: number; pending?: boolean; sending?: boolean; receiving?: boolean; retryable?: boolean; repeatable?: boolean; reselect?: boolean; busy?: boolean; speedBytesPerSec?: number }
export type QueueSource = {
  sessionId: string
  direction: 'upload' | 'download'
  localPath: string
  remotePath: string
  name: string
  size: number
  file?: File
  nativeFolder?: FileSystemDirectoryHandle
  checkpoint?: UploadCheckpoint
  verify?: boolean
  initializing?: boolean
  invalid?: string
}
interface QueueItem {
  source: QueueSource
  id: string
  serverId?: string
  priority: number
  sent: number
  state: TransferState
  error?: string
  busy?: boolean
}
interface QueueAdapter {
  run: (source: QueueSource, id: string, signal: AbortSignal, progress: (bytes: number) => void) => Promise<{ transferId: string }>
  cancel: (serverId: string) => void
  refresh: () => void
  control?: (id: string, kind: 'pause' | 'resume') => Promise<void>
  controlUpload?: SftpApi['controlUpload']
  listUploads?: SftpApi['listUploads']
}
export function isActive(state: TransferState) { return state === 'queued' || state === 'running' || state === 'paused' }

const block = 4 * 1024 ** 2
const hex = (bytes: Uint8Array) => Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('')
async function digest(blob: Blob) {
  return new Uint8Array(await crypto.subtle.digest('SHA-256', await blob.arrayBuffer()))
}
export async function fingerprint(file: File) {
  return hex(await digest(new Blob([file.slice(0, block / 4), file.slice(-block / 4), `${file.size}:${file.lastModified}`])))
}
async function verifyPrefix(file: File, ack: UploadAck, signal: AbortSignal) {
  const hashes = new Uint8Array(Math.ceil(ack.offset / block) * 32)
  for (let start = 0; start < ack.offset; start += block) {
    signal.throwIfAborted()
    hashes.set(await digest(file.slice(start, Math.min(start + block, ack.offset))), start / block * 32)
  }
  return hex(await digest(new Blob([hashes]))) === ack.prefixDigest
}
export async function uploadBlocks(api: Pick<SftpApi, 'initUpload' | 'sendChunk'>, source: QueueSource, clientUploadId: string, signal: AbortSignal, progress: (n: number) => void) {
  const {file, sessionId, remotePath, size} = source
  if (!file) throw new Error('请选择原文件继续上传')
  const mismatch = (): never => { delete source.file; throw new Error('文件与原上传不匹配') }
  const hash = await fingerprint(file)
  if (source.checkpoint && (file.size !== size || hash !== source.checkpoint.fingerprint)) mismatch()
  const input = {sessionId, remotePath, size, clientUploadId, fingerprint: hash}
  let conflicts = 0
  for (;;) {
    signal.throwIfAborted()
    const uploadId = source.checkpoint?.uploadId
    source.initializing = true
    let ack = await api.initUpload({...input, uploadId})
    source.initializing = false
    if (!ack.uploadId || (uploadId && uploadId !== ack.uploadId) || ack.size !== size || !Number.isSafeInteger(ack.offset) || ack.offset < 0 || ack.offset > size || (ack.offset !== size && ack.offset % block)) throw new Error('服务器返回了无效响应，请重试')
    source.checkpoint = {...input, ...ack}
    if (source.verify && ack.offset && !await verifyPrefix(file, ack, signal)) mismatch()
    source.verify = false
    progress(ack.offset)
    if (ack.state === 'done' && ack.offset === size) return {transferId: ack.uploadId}
    do {
      signal.throwIfAborted()
      const {offset, uploadId: id} = ack
      const body = file.slice(offset, offset + block)
      try { ack = await api.sendChunk(id, offset, body, signal) }
      catch (error) {
        if ((error as {status?: number})?.status === 409 && !conflicts++) break
        throw error
      }
      if (ack.uploadId !== id || ack.size !== size || ack.offset !== offset + body.size || (ack.state === 'done') !== (ack.offset === size) || !['running', 'done'].includes(ack.state)) throw new Error('服务器返回了无效响应，请重试')
      source.checkpoint = {...input, ...ack}
      progress(ack.offset)
      if (ack.state === 'done') return {transferId: id}
    } while (ack.offset < size)
  }
}

export class UploadQueue {
  private listeners = new Set<() => void>()
  private items: QueueItem[] = []
  private server: TransferTask[] = []
  private cleared = new Set<string>()
  private speeds = new Map<string, TransferSpeedSample>()
  private current?: { item: QueueItem; controller: AbortController }
  private adapter: QueueAdapter
  private processing = true
  private snapshot = { tasks: [] as QueueTask[], processing: true }
  constructor(adapter: QueueAdapter) { this.adapter = adapter }
  getSnapshot = () => this.snapshot
  subscribe = (listener: () => void) => {
    this.listeners.add(listener)
    return () => { this.listeners.delete(listener) }
  }
  private publish() {
    const byId = new Map(this.server.map(task => [task.id, task]))
    const byClient = new Map(this.server.filter(task => task.clientUploadId).map(task => [task.clientUploadId, task]))
    const rows = this.items.map((item): QueueTask => {
      const source = item.source
      const record = item.serverId ? byId.get(item.serverId) : byClient.get(item.id)
      if (record) {
        byId.delete(record.id)
        item.serverId = record.id
        if (!isActive(record.state) || record.state === 'paused' || item.state === 'paused') {
          item.state = record.state
          item.error = record.error
          if (item.state === 'done') delete source.file
        }
      }
      const state = isActive(item.state) ? record?.state ?? item.state : item.state
      const totalBytes = record?.totalBytes || source.size
      const doneBytes = state === 'done' ? totalBytes : record?.doneBytes ?? item.sent
      return {
        ...record, id: item.id, transferId: item.serverId ?? item.id, sessionId: source.sessionId,
        name: source.name, localPath: source.localPath, remotePath: source.remotePath, direction: source.direction,
        priority: item.priority, pending: item.state === 'queued', sending: !!source.file && !record && state === 'running',
        receiving: !!source.nativeFolder && state === 'running',
        resumable: !!source.file || !!source.checkpoint || record?.resumable, busy: item.busy,
        reselect: !!source.checkpoint && !source.file && state === 'paused',
        repeatable: !source.invalid && !source.nativeFolder && (!source.checkpoint || !!source.file) && !isActive(state),
        retryable: !source.invalid && (!source.checkpoint || !!source.file) && (state === 'failed' || state === 'canceled'),
        status: state, state, doneBytes, totalBytes, error: item.error ?? record?.error,
        progress: totalBytes > 0 ? Math.min(100, Math.floor(doneBytes / totalBytes * 100)) : state === 'done' ? 100 : 0,
      }
    })
    for (const task of byId.values()) {
      if (!this.cleared.has(task.id) && !this.cleared.has(task.clientUploadId ?? '')) {
        const repeatable = !!(task.remotePath && task.localPath && task.direction && task.sessionId && !task.clientUploadId)
        rows.push({ ...task, retryable: repeatable, repeatable })
      }
    }
    const at = typeof performance !== 'undefined' ? performance.now() : Date.now()
    for (const row of rows) {
      const sample = nextTransferSpeed(this.speeds.get(row.id), row.state === 'running', row.doneBytes, at)
      if (sample) {
        this.speeds.set(row.id, sample)
        row.speedBytesPerSec = sample.bps
      } else {
        this.speeds.delete(row.id)
        delete row.speedBytesPerSec
      }
    }
    this.snapshot = { tasks: rows, processing: this.processing }
    this.listeners.forEach(listener => listener())
  }
  reconcile = (server: TransferTask[]) => {
    this.server = server
    this.publish()
    // Server-side copy jobs return an ID before completion. Wait for REST/WS confirmation.
    if (this.current?.item.serverId && !this.current.item.source.file && (!isActive(this.current.item.state) || this.current.item.state === 'paused')) {
      this.current = undefined
      this.startNext()
    }
  }
  restore = (uploads: UploadCheckpoint[]) => {
    for (const checkpoint of uploads) {
      const {clientUploadId: id, remotePath, sessionId, size, offset} = checkpoint
      if (this.items.some(item => item.id === id) || this.cleared.has(id)) continue
      const name = remotePath.split('/').pop() || remotePath
      this.items.push({id, state: 'paused', sent: offset, priority: 0,
        source: {checkpoint, sessionId, size, remotePath, name, direction: 'upload', localPath: name, verify: true}})
    }
    this.publish()
  }
  private async interrupt(item: QueueItem, operation: 'pause' | 'cancel') {
    item.busy = true
    this.publish()
    try {
      if (!item.source.checkpoint && item.source.initializing && this.adapter.listUploads) {
        const {uploads} = await this.adapter.listUploads(item.source.sessionId)
        item.source.checkpoint = (uploads ?? []).find(task => task.clientUploadId === item.id)
      }
      const {checkpoint} = item.source
      const ack = checkpoint && await this.adapter.controlUpload?.(checkpoint.uploadId, operation)
      if (ack) item.sent = ack.offset
      item.state = ack?.state === 'done' ? 'done' : operation === 'pause' ? 'paused' : 'canceled'
      item.error = undefined
    } catch (error) {
      const expired = (error as {status?: number})?.status === 404
      item.state = expired ? operation === 'cancel' ? 'canceled' : 'failed' : 'paused'
      item.error = expired ? '上传断点已过期，请重新上传' : (error as Error).message
    } finally { item.busy = false; this.publish() }
  }
  pause = (id: string) => {
    const item = this.items.find(row => row.id === id)
    if (item?.source.file && this.current?.item === item) {
      item.busy = true
      this.current.controller.abort('pause')
      this.publish()
    } else void this.adapter.control?.(item?.serverId ?? id, 'pause')
  }
  resume = (id: string, file?: File) => {
    const item = this.items.find(row => row.id === id)
    if (!item || item.serverId) { void this.adapter.control?.(item?.serverId ?? id, 'resume'); return }
    if (item.state !== 'paused' || item.busy) return
    if (file) { item.source.file = file; item.source.verify = true }
    if (!item.source.file) return
    item.state = 'queued'
    item.error = undefined
    this.publish()
    this.startNext()
  }
  enqueue = (sources: QueueSource[], priority = 0) => {
    for (const source of sources) {
      const invalid = source.invalid || (!source.name || /[\\/\u0000-\u001f]/.test(source.name) || ['.', '..'].includes(source.name) ? '文件名称不能包含路径分隔符' : undefined)
      this.items.push({ source: { ...source, invalid }, id: crypto.randomUUID(), priority, sent: 0, state: invalid ? 'failed' : 'queued', error: invalid })
    }
    this.publish()
    this.startNext()
  }
  toggleProcessing = () => {
    this.processing = !this.processing
    this.publish()
    this.startNext()
  }
  setPriority = (id: string, priority: number) => {
    const item = this.items.find(row => row.id === id && row.state === 'queued')
    if (item) { item.priority = priority; this.publish() }
  }
  cancel = (id: string) => {
    const item = this.items.find(row => row.id === id)
    if (!item) { this.adapter.cancel(id); return }
    if (!isActive(item.state)) return
    if (!item.serverId && (item.state === 'queued' || item.state === 'paused')) {
      item.state = 'paused'
      void this.interrupt(item, 'cancel')
      return
    }
    if (item.serverId) this.adapter.cancel(item.serverId)
    if (this.current?.item === item) this.current.controller.abort()
  }
  stopAll = () => {
    for (const row of this.snapshot.tasks) if (isActive(row.state)) this.cancel(row.id)
  }
  remove = (ids: string[]) => {
    const selected = new Set(ids)
    const removed = new Set<string>()
    for (const row of this.snapshot.tasks) if (selected.has(row.id) && !isActive(row.state)) {
      removed.add(row.id)
      this.cleared.add(row.id)
      this.cleared.add(row.transferId)
    }
    this.items = this.items.filter(row => !removed.has(row.id))
    this.publish()
  }
  clear = (kind: 'failed' | 'done') => {
    this.remove(this.snapshot.tasks.filter(row => kind === 'done' ? row.state === 'done' : row.state === 'failed' || row.state === 'canceled').map(row => row.id))
  }
  repeat = (ids: string[]) => {
    const selected = new Set(ids)
    const sources: QueueSource[] = []
    for (const task of this.snapshot.tasks) {
      if (!selected.has(task.id) || isActive(task.state)) continue
      const item = this.items.find(row => row.id === task.id)
      if (item) {
        if (item.source.invalid || (item.source.checkpoint && !item.source.file)) continue
        sources.push({ ...item.source, checkpoint: undefined, initializing: false, verify: false })
      } else if (task.sessionId && task.direction && task.localPath && task.remotePath && !task.clientUploadId) {
        sources.push({sessionId: task.sessionId, direction: task.direction, localPath: task.localPath, remotePath: task.remotePath, size: task.totalBytes, name: task.name})
      }
    }
    if (sources.length) this.enqueue(sources)
    return sources.length
  }
  retry = (id: string) => {
    const task = this.snapshot.tasks.find(row => row.id === id)
    if (!task?.retryable || isActive(task.state) || task.state === 'done') return
    const item = this.items.find(row => row.id === id)
    const { direction, localPath, remotePath, name, totalBytes, sessionId } = task
    if (item) this.enqueue([{...item.source, checkpoint: undefined, initializing: false, verify: false}], item.priority)
    else if (sessionId && localPath && remotePath && direction) this.enqueue([{ direction, localPath, remotePath, name, size: totalBytes, sessionId }])
  }
  dispose = () => {
    this.current?.controller.abort()
    this.current = undefined
    this.items = []
    this.server = []
    this.cleared.clear()
    this.speeds.clear()
    this.publish()
  }
  private startNext() {
    if (!this.processing || this.current) return
    const item = this.items.filter(row => row.state === 'queued').sort((a, b) => b.priority - a.priority)[0]
    if (!item) return
    const controller = new AbortController()
    this.current = { item, controller }
    item.state = 'running'
    this.publish()
    const browser = !!item.source.file || !!item.source.nativeFolder
    void this.adapter.run(item.source, item.id, controller.signal, bytes => {
      if (this.current?.item !== item || controller.signal.aborted) return
      item.sent = bytes
      this.publish()
    }).then(result => {
      if (this.current?.item !== item) return
      if (!item.source.nativeFolder) item.serverId = result.transferId
      if (browser) {
        item.state = 'done'
        item.busy = false
        delete item.source.file
      } else if (controller.signal.aborted) this.adapter.cancel(result.transferId)
    }).catch(async (error: unknown) => {
      if (this.current?.item !== item) return
      const status = (error as {status?: number})?.status
      const lostInit = item.source.initializing && (!status || status >= 500)
      if (browser && (controller.signal.aborted || item.source.checkpoint || lostInit)) {
        if (controller.signal.aborted) await this.interrupt(item, controller.signal.reason === 'pause' ? 'pause' : 'cancel')
        else {
          const expired = (error as {status?: number})?.status === 404
          item.state = expired ? 'failed' : 'paused'
          item.error = expired ? '上传断点已过期，请重新上传' : (error as Error).message
        }
        return
      }
      item.state = controller.signal.aborted ? 'canceled' : 'failed'
      if (item.state === 'failed') item.error = error instanceof Error ? error.message : '请求失败，请重试'
    }).finally(() => {
      if (this.current?.item !== item) return
      this.publish()
      this.adapter.refresh()
      if (!isActive(item.state) || item.state === 'paused') { this.current = undefined; this.startNext() }
    })
  }
}
