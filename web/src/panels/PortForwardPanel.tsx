// 端口转发面板：按会话读取、创建与停止真实后端转发。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 监听仅在用户指定地址绑定；响应到达前不伪造成功，过期请求不得跨会话回填。
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { api, errorMessage, type PortForward, type PortForwardInput, type PortForwardType } from '../lib/api'
import { IconClose } from '../icons'
import '../styles/modal.css'

export function AdvancedPanelFrame({ title, testId, size = 'default', onClose, children }: { title: string; testId: string; size?: 'default' | 'narrow'; onClose: () => void; children: ReactNode }) {
  const dialog = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null
    // 有输入框时优先聚焦输入框：X 关闭键被自动聚焦会一直挂着焦点环，看起来像「按钮被选中」。
    const target = dialog.current?.querySelector<HTMLElement>('input:not(:disabled), select:not(:disabled), textarea:not(:disabled)')
      ?? dialog.current?.querySelector<HTMLElement>('button:not(:disabled)')
    target?.focus()
    const key = (event: KeyboardEvent) => {
      if (event.key === 'Escape') { event.preventDefault(); onClose() }
      if (event.key !== 'Tab') return
      const controls = dialog.current?.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), a[href]')
      if (!controls?.length) return
      const first = controls[0], last = controls[controls.length - 1]
      if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last.focus() }
      else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first.focus() }
    }
    document.addEventListener('keydown', key)
    return () => { document.removeEventListener('keydown', key); if (previous?.isConnected) previous.focus() }
  }, [onClose])
  return createPortal(<div className="modal-mask" onMouseDown={event => { if (event.target === event.currentTarget) onClose() }}>
    <div ref={dialog} className={`modal session-modal${size === 'narrow' ? ' is-narrow' : ''}`} role="dialog" aria-modal="true" aria-label={title} data-testid={testId}>
      {/* 右上角统一用 X 图标关闭（与新建/编辑会话弹窗一致），不再放「关闭」文字按钮。 */}
      <header className="modal-header"><h2>{title}</h2><button type="button" className="session-modal-close" data-testid={`${testId}-close`} aria-label={`关闭${title}`} onClick={onClose}><IconClose size={16} /></button></header>
      <div className="modal-body" style={{ display: 'block', overflow: 'auto' }}>{children}</div>
    </div>
  </div>, document.body)
}

export function portForwardPayload(sessionId: string, targetHost: string, targetPort: string, listenPort: string, listenHost = '127.0.0.1'): PortForwardInput {
  const target = Number(targetPort), listen = listenPort.trim() ? Number(listenPort) : 0
  if (!targetHost.trim()) throw new Error('请输入目标主机')
  if (!Number.isInteger(target) || target < 1 || target > 65535) throw new Error('目标端口范围为 1–65535')
  if (!Number.isInteger(listen) || listen < 0 || listen > 65535) throw new Error('监听端口范围为 0–65535，留空自动分配')
  if (!/^(localhost|127\.0\.0\.1|::1)$/i.test(listenHost.trim())) throw new Error('监听主机仅支持本机回环地址')
  return { sessionId, type: 'local', listenHost: listenHost.trim(), listenPort: listen, targetHost: targetHost.trim(), targetPort: target }
}
function portNumber(value: string, name: string, zeroAllowed = false): number {
  const parsed = value.trim() ? Number(value) : 0
  if (!Number.isInteger(parsed) || parsed < (zeroAllowed ? 0 : 1) || parsed > 65535) throw new Error(`${name}范围为 ${zeroAllowed ? '0–65535' : '1–65535'}`)
  return parsed
}

export default function PortForwardPanel({ sessionId, onClose }: { sessionId: string; onClose: () => void }) {
  const [forwards, setForwards] = useState<PortForward[]>([])
  const [type, setType] = useState<PortForwardType>('local')
  const [targetHost, setTargetHost] = useState('')
  const [targetPort, setTargetPort] = useState('')
  const [listenHost, setListenHost] = useState('127.0.0.1')
  const [listenPort, setListenPort] = useState('')
  const [remoteHost, setRemoteHost] = useState('127.0.0.1')
  const [remotePort, setRemotePort] = useState('')
  const [localHost, setLocalHost] = useState('127.0.0.1')
  const [localPort, setLocalPort] = useState('')
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [revision, setRevision] = useState(0)
  const operation = useRef(false)
  const current = useRef(0)
  useEffect(() => {
    const generation = ++current.current
    const controller = new AbortController()
    setLoading(true); setError(''); setForwards([])
    api.portforwards.list(sessionId, controller.signal).then(result => {
      if (!controller.signal.aborted && generation === current.current) setForwards(result.forwards)
    }).catch(cause => { if (!controller.signal.aborted) setError(errorMessage(cause)) })
      .finally(() => { if (!controller.signal.aborted) setLoading(false) })
    return () => { controller.abort(); ++current.current }
  }, [sessionId, revision])
  const create = async () => {
    if (operation.current || loading) return
    let payload: PortForwardInput
    try {
      if (type === 'local') payload = portForwardPayload(sessionId, targetHost, targetPort, listenPort, listenHost)
      else if (type === 'dynamic') {
        const host = listenHost.trim() || '127.0.0.1'
        if (/[\r\n\x00]/.test(host)) throw new Error('监听主机无效')
        payload = { sessionId, type, listenHost: host, listenPort: portNumber(listenPort, '监听端口', true) }
      } else {
        const remote = remoteHost.trim(), local = localHost.trim() || '127.0.0.1'
        if (!remote || /[\r\n\x00]/.test(remote + local)) throw new Error('远端监听主机无效')
        payload = { sessionId, type, remoteHost: remote, remotePort: portNumber(remotePort, '远端端口', true), localHost: local, localPort: portNumber(localPort, '本地目标端口') }
      }
    } catch (cause) { setError(errorMessage(cause)); return }
    operation.current = true; setBusy(true); setError('')
    const generation = current.current
    try {
      const forward = await api.portforwards.create(payload)
      if (generation !== current.current) return
      setForwards(items => [...items, forward]); setListenPort('')
    } catch (cause) { if (generation === current.current) setError(errorMessage(cause)) }
    finally { operation.current = false; setBusy(false) }
  }
  const stop = async (id: string) => {
    if (operation.current || loading) return
    operation.current = true; setBusy(true); setError('')
    const generation = current.current
    try {
      await api.portforwards.stop(id)
      if (generation === current.current) setForwards(items => items.filter(item => item.id !== id))
    } catch (cause) { if (generation === current.current) setError(errorMessage(cause)) }
    finally { operation.current = false; setBusy(false) }
  }
  const address = (host: string, port: number) => `${host}:${port}`
  return <AdvancedPanelFrame title="端口转发" testId="port-forward-panel" onClose={onClose}>
    <p>选择本地转发、远端转发或 SOCKS5 动态转发。端口填 0 或留空可由系统自动分配。</p>
    <form onSubmit={event => { event.preventDefault(); void create() }}>
      <label>类型<select className="session-modal-control" data-testid="port-forward-type" value={type} onChange={event => { setType(event.target.value as PortForwardType); setError('') }}>
        <option value="local">本地（local）</option><option value="remote">远端（remote）</option><option value="dynamic">动态 SOCKS5（dynamic）</option>
      </select></label>
      {type === 'local' && <>
        <label>目标主机<input className="session-modal-control" data-testid="port-forward-target-host" value={targetHost} onChange={event => setTargetHost(event.target.value)} /></label>
        <label>目标端口<input className="session-modal-control" data-testid="port-forward-target-port" type="number" min={1} max={65535} value={targetPort} onChange={event => setTargetPort(event.target.value)} /></label>
        <label>本地监听主机<input className="session-modal-control" data-testid="port-forward-listen-host" value={listenHost} onChange={event => setListenHost(event.target.value)} /></label>
        <label>本地监听端口（留空自动）<input className="session-modal-control" data-testid="port-forward-listen-port" type="number" min={0} max={65535} value={listenPort} onChange={event => setListenPort(event.target.value)} /></label>
      </>}
      {type === 'remote' && <>
        <label>远端监听主机<input className="session-modal-control" data-testid="port-forward-remote-host" value={remoteHost} onChange={event => setRemoteHost(event.target.value)} /></label>
        <label>远端监听端口（0 自动）<input className="session-modal-control" data-testid="port-forward-remote-port" type="number" min={0} max={65535} value={remotePort} onChange={event => setRemotePort(event.target.value)} /></label>
        <label>本地目标主机<input className="session-modal-control" data-testid="port-forward-remote-local-host" value={localHost} onChange={event => setLocalHost(event.target.value)} /></label>
        <label>本地目标端口<input className="session-modal-control" data-testid="port-forward-remote-local-port" type="number" min={1} max={65535} value={localPort} onChange={event => setLocalPort(event.target.value)} /></label>
      </>}
      {type === 'dynamic' && <>
        <label>本地 SOCKS5 监听主机<input className="session-modal-control" data-testid="port-forward-dynamic-listen-host" value={listenHost} onChange={event => setListenHost(event.target.value)} /></label>
        <label>本地 SOCKS5 监听端口（留空自动）<input className="session-modal-control" data-testid="port-forward-dynamic-listen-port" type="number" min={0} max={65535} value={listenPort} onChange={event => setListenPort(event.target.value)} /></label>
      </>}
      <button type="submit" className="session-modal-button" data-testid="port-forward-create" disabled={busy || loading}>{busy ? '处理中…' : '新增转发'}</button>
      <button type="button" className="session-modal-button" data-testid="port-forward-refresh" disabled={busy || loading} onClick={() => setRevision(value => value + 1)}>刷新</button>
    </form>
    {loading && <p role="status" data-testid="port-forward-loading">加载中…</p>}
    {error && <p role="alert" data-testid="port-forward-error">{error}</p>}
    {!loading && !error && !forwards.length && <p data-testid="port-forward-empty">暂无端口转发</p>}
    <ul data-testid="port-forward-list">{forwards.map(item => <li key={item.id} data-testid={`port-forward-item-${item.id}`}>
      <span>{item.type === 'remote' ? `${address(item.remoteHost || item.listenHost, item.remotePort || item.listenPort)} → ${address(item.localHost || item.targetHost, item.localPort || item.targetPort)}` : item.type === 'dynamic' ? `${address(item.listenHost, item.listenPort)} → SOCKS5 任意目标` : `${address(item.listenHost, item.listenPort)} → ${address(item.targetHost, item.targetPort)}`} · {item.type} · {item.state}</span>
      <button type="button" className="session-modal-button" data-testid={`port-forward-stop-${item.id}`} disabled={busy || loading} onClick={() => { void stop(item.id) }}>停止</button>
    </li>)}</ul>
  </AdvancedPanelFrame>
}
