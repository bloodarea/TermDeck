// WebSocket 信封与 UTF-8/base64 编解码；与终端契约保持一致。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 不接受裸文本 data、非法状态或超过 1MB 的信封。
export interface Envelope {
  type: string
  sessionId?: string
  channelId?: string
  payload?: unknown
}
export type TerminalState = 'connecting' | 'connected' | 'disconnected'
export type TerminalPayload = Record<string, unknown>
export function openTerminalSocket(): WebSocket {
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
  return new WebSocket(`${proto}//${window.location.host}/ws`)
}
export function encode(msg: Envelope): string {
  const raw = JSON.stringify(msg)
  if (new TextEncoder().encode(raw).length > 1024 * 1024) throw new Error('终端消息超过 1MB')
  return raw
}
export function decodeBase64(data: string): Uint8Array {
  if (!/^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$/.test(data)) throw new Error('无效的终端 base64 数据')
  return Uint8Array.from(atob(data), (char) => char.charCodeAt(0))
}
export function encodeBase64(data: string): string {
  const bytes = new TextEncoder().encode(data)
  let binary = ''
  for (const byte of bytes) binary += String.fromCharCode(byte)
  return btoa(binary)
}
export function decode(raw: string): Envelope {
  if (new TextEncoder().encode(raw).length > 1024 * 1024) throw new Error('终端消息超过 1MB')
  const value: unknown = JSON.parse(raw)
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error('无效的终端信封')
  const msg = value as Envelope
  if (typeof msg.type !== 'string' || (msg.channelId !== undefined && typeof msg.channelId !== 'string') || (msg.sessionId !== undefined && typeof msg.sessionId !== 'string')) throw new Error('无效的终端信封字段')
  if (!msg.payload || typeof msg.payload !== 'object' || Array.isArray(msg.payload)) throw new Error('无效的终端 payload')
  const p = msg.payload as TerminalPayload
  if (msg.type === 'terminal.data') {
    if (typeof p.data !== 'string') throw new Error('缺少终端数据')
    decodeBase64(p.data)
  } else if (msg.type === 'terminal.state') {
    if (typeof p.state !== 'string' || !['connecting', 'connected', 'disconnected'].includes(p.state)) throw new Error('无效的终端状态')
  } else if (msg.type === 'terminal.error') {
    if (typeof p.code !== 'string' || (p.message !== undefined && typeof p.message !== 'string')) throw new Error('无效的终端错误')
  } else if (msg.type === 'terminal.exit') {
    if (typeof p.code !== 'number' || !Number.isFinite(p.code) || typeof p.reason !== 'string') throw new Error('无效的终端退出事件')
  } else if (msg.type === 'terminal.ping' || msg.type === 'terminal.pong') {
    if (typeof p.t !== 'number' || !Number.isFinite(p.t)) throw new Error('无效的终端心跳')
  }
  return msg
}
