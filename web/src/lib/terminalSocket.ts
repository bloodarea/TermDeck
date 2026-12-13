// 终端单连接多通道客户端；仅恢复 open 描述，不缓存或重放输入。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 注入 socket/clock/timer 供离线测试；Cookie 由浏览器握手自动携带。
import { decode, decodeBase64, encode, encodeBase64, openTerminalSocket, type Envelope, type TerminalPayload } from './ws'

export interface SocketLike {
  readyState: number
  onopen: ((event: Event) => void) | null
  onmessage: ((event: MessageEvent) => void) | null
  onclose: ((event: CloseEvent) => void) | null
  onerror: ((event: Event) => void) | null
  send(data: string): void
  close(): void
}
interface Channel { sessionId: string; cols: number; rows: number; sent: boolean; connected: boolean }
export type SocketEvent =
  | { type: 'message'; message: Envelope; data?: Uint8Array }
  | { type: 'latency'; tabId: string; latency: number }
  | { type: 'disconnected'; tabIds: string[] }
  | { type: 'protocol-error'; message: string }
  | { type: 'connection-failed'; tabIds: string[]; message: string; unauthorized: boolean }
interface Options {
  createSocket?: () => SocketLike
  now?: () => number
  schedule?: (callback: () => void, ms: number) => ReturnType<typeof setTimeout>
  cancel?: (timer: ReturnType<typeof setTimeout>) => void
  probeAuth?: () => Promise<{ status: number }>
  onUnauthorized?: () => void
}
export class TerminalSocket {
  private socket: SocketLike | null = null
  private channels = new Map<string, Channel>()
  private listeners = new Set<(event: SocketEvent) => void>()
  private globalListeners = new Set<(message: Envelope) => void>()
  private retryTimer?: ReturnType<typeof setTimeout>
  private pingTimer?: ReturnType<typeof setTimeout>
  private attempts = 0
  private stopped = false
  private pendingPings = new Map<string, number>()
  private createSocket: () => SocketLike
  private now: () => number
  private schedule: NonNullable<Options['schedule']>
  private cancel: NonNullable<Options['cancel']>
  private probeAuth: NonNullable<Options['probeAuth']>
  private onUnauthorized: NonNullable<Options['onUnauthorized']>
  private generation = 0
  constructor(options: Options = {}) {
    this.createSocket = options.createSocket ?? openTerminalSocket
    this.now = options.now ?? Date.now
    this.schedule = options.schedule ?? setTimeout
    this.cancel = options.cancel ?? clearTimeout
    this.probeAuth = options.probeAuth ?? (() => fetch('/api/auth/me', { credentials: 'include', cache: 'no-store', signal: AbortSignal.timeout(5000) }))
    this.onUnauthorized = options.onUnauthorized ?? (() => { if (typeof window !== 'undefined') window.location.hash = '#/login' })
  }
  subscribe(listener: (event: SocketEvent) => void): () => void {
    this.listeners.add(listener)
    return () => { this.listeners.delete(listener) }
  }
  subscribeGlobal(listener: (message: Envelope) => void): () => void {
    this.globalListeners.add(listener)
    return () => { this.globalListeners.delete(listener) }
  }
  private emit(event: SocketEvent) { for (const listener of this.listeners) listener(event) }
  connect() {
    this.stopped = false
    if (this.socket || this.retryTimer !== undefined) return
    this.attempts = 0
    this.dial()
  }
  private dial() {
    const generation = ++this.generation
    let opened = false
    let socket: SocketLike
    try { socket = this.createSocket() } catch { this.disconnected(false); void this.handshakeFailed(generation); return }
    this.socket = socket
    socket.onopen = () => {
      if (this.socket !== socket) return
      opened = true
      // Do not reset attempts here: a flapping open/close must still stop after three retries.
      for (const [id, channel] of this.channels) this.sendOpen(id, channel)
      this.heartbeat()
    }
    socket.onmessage = (event) => {
      if (this.socket !== socket) return
      try {
        if (typeof event.data !== 'string') throw new Error('终端仅接受 JSON 文本信封')
        this.receive(decode(event.data))
      } catch (error) { this.emit({ type: 'protocol-error', message: error instanceof Error ? error.message : '无效的终端消息' }) }
    }
    socket.onclose = () => {
      if (this.socket !== socket) return
      this.socket = null
      this.disconnected(opened)
      if (!opened) void this.handshakeFailed(generation)
    }
    socket.onerror = () => { if (this.socket === socket) socket.close() }
  }
  private async handshakeFailed(generation: number) {
    let unauthorized = false
    let message = '无法连接终端服务，请检查网络或服务是否启动后重试'
    try {
      const response = await this.probeAuth()
      unauthorized = response.status === 401
      if (unauthorized) message = '登录已失效，请重新登录'
      else if (response.status >= 500) message = '终端服务暂不可用，请稍后重试'
      else if (response.status === 403) message = '当前账号无权访问终端服务'
    } catch { /* Network failures are not an authentication verdict. */ }
    if (generation !== this.generation || this.stopped || !this.channels.size) return
    this.emit({ type: 'connection-failed', tabIds: [...this.channels.keys()], message, unauthorized })
    if (unauthorized) {
      this.stopped = true
      this.onUnauthorized()
    } else this.scheduleReconnect()
  }
  private disconnected(reconnect = true) {
    if (this.pingTimer !== undefined) this.cancel(this.pingTimer)
    this.pingTimer = undefined
    this.pendingPings.clear()
    for (const channel of this.channels.values()) { channel.sent = false; channel.connected = false }
    this.emit({ type: 'disconnected', tabIds: [...this.channels.keys()] })
    if (reconnect) this.scheduleReconnect()
  }
  private scheduleReconnect() {
    if (!this.stopped && this.channels.size && this.attempts < 3) {
      const delay = 500 * 2 ** this.attempts++
      this.retryTimer = this.schedule(() => { this.retryTimer = undefined; this.dial() }, delay)
    }
  }
  private send(message: Envelope): boolean {
    if (this.socket?.readyState !== 1) return false
    try { this.socket.send(encode(message)); return true } catch { return false }
  }
  private sendOpen(tabId: string, channel: Channel) {
    channel.sent = this.send({ type: 'terminal.open', channelId: tabId, sessionId: channel.sessionId, payload: { sessionId: channel.sessionId, cols: channel.cols, rows: channel.rows } })
  }
  open(tabId: string, sessionId: string, cols: number, rows: number) {
    const previous = this.channels.get(tabId)
    if (previous?.sent) return
    const channel = { sessionId, cols, rows, sent: false, connected: false }
    this.channels.set(tabId, channel)
    this.connect()
    if (this.socket?.readyState === 1) this.sendOpen(tabId, channel)
  }
  retry(tabId: string) {
    const channel = this.channels.get(tabId)
    if (!channel) return
    channel.sent = false
    channel.connected = false
    // User retry must not disappear behind a pending automatic-backoff timer.
    if (this.retryTimer !== undefined) this.cancel(this.retryTimer)
    this.retryTimer = undefined
    if (this.socket && this.socket.readyState !== 1) {
      const previous = this.socket
      this.socket = null
      ++this.generation
      previous.close()
    }
    this.connect()
    if (this.socket?.readyState === 1) this.sendOpen(tabId, channel)
  }
  write(tabId: string, data: string): boolean {
    const channel = this.channels.get(tabId)
    if (!channel?.connected) return false
    return this.send({ type: 'terminal.data', channelId: tabId, sessionId: channel.sessionId, payload: { data: encodeBase64(data) } })
  }
  resize(tabId: string, cols: number, rows: number) {
    const channel = this.channels.get(tabId)
    if (!channel || cols < 1 || rows < 1) return
    channel.cols = cols; channel.rows = rows
    if (channel.connected) this.send({ type: 'terminal.resize', channelId: tabId, payload: { cols, rows } })
  }
  close(tabId: string) {
    if (this.channels.has(tabId)) this.send({ type: 'terminal.close', channelId: tabId, payload: {} })
    this.channels.delete(tabId)
    this.pendingPings.delete(tabId)
    if (!this.channels.size) this.disconnect()
  }
  disconnect() {
    ++this.generation
    this.stopped = true
    if (this.retryTimer !== undefined) this.cancel(this.retryTimer)
    if (this.pingTimer !== undefined) this.cancel(this.pingTimer)
    this.retryTimer = undefined; this.pingTimer = undefined
    const socket = this.socket
    this.socket = null
    socket?.close()
    this.channels.clear()
    this.pendingPings.clear()
  }
  private receive(message: Envelope) {
    const p = message.payload as TerminalPayload
    const tabId = message.channelId
    if (message.type === 'terminal.ping') {
      this.send({ type: 'terminal.pong', channelId: tabId, payload: { t: p.t } }); return
    }
    if (message.type === 'terminal.pong') {
      const ids = tabId ? [tabId] : [...this.channels.keys()]
      for (const id of ids) {
        if (this.pendingPings.get(id) !== p.t) continue
        this.pendingPings.delete(id)
        this.emit({ type: 'latency', tabId: id, latency: Math.max(0, this.now() - Number(p.t)) })
      }
      return
    }
    if (!tabId && message.type === 'transfer.progress') {
      for (const listener of this.globalListeners) listener(message)
      return
    }
    if (!tabId || !this.channels.has(tabId)) return
    const channel = this.channels.get(tabId)!
    if (message.type === 'terminal.state') {
      channel.connected = p.state === 'connected'
      if (p.state === 'disconnected') channel.sent = false
      if (channel.connected) {
        this.send({ type: 'terminal.resize', channelId: tabId, payload: { cols: channel.cols, rows: channel.rows } })
        this.ping(tabId)
      }
    }
    if (message.type === 'terminal.exit' || message.type === 'terminal.error' || message.type === 'terminal.close') { channel.connected = false; channel.sent = false }
    this.emit({ type: 'message', message, ...(message.type === 'terminal.data' ? { data: decodeBase64(String(p.data)) } : {}) })
  }
  private ping(tabId: string) {
    const t = this.now()
    if (this.send({ type: 'terminal.ping', channelId: tabId, payload: { t } })) this.pendingPings.set(tabId, t)
  }
  private heartbeat() {
    for (const id of this.channels.keys()) this.ping(id)
    this.pingTimer = this.schedule(() => this.heartbeat(), 10000)
  }
}
export const terminalSocket = new TerminalSocket()
if (typeof window !== 'undefined') window.addEventListener('pagehide', () => terminalSocket.disconnect())
