// SSH 会话日志列表与鉴权下载；日志内容不进入组件状态。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 空列表明确提示需启用日志；下载错误同样显示后端可读原因。
import { useT } from '../lib/i18n'
import { useEffect, useRef, useState } from 'react'
import { api, errorMessage, type SessionLog } from '../lib/api'
import { AdvancedPanelFrame } from './PortForwardPanel'

export default function SessionLogsPanel({ sessionId, onClose }: { sessionId: string; onClose: () => void }) {
  const t = useT()
  const [logs, setLogs] = useState<SessionLog[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [revision, setRevision] = useState(0)
  const operation = useRef(false)
  const current = useRef(0)
  useEffect(() => {
    const generation = ++current.current
    const controller = new AbortController()
    setLogs([]); setError(''); setLoading(true)
    api.sessions.logs(sessionId, controller.signal).then(result => {
      if (!controller.signal.aborted && generation === current.current) setLogs(result.logs)
    }).catch(cause => { if (!controller.signal.aborted) setError(errorMessage(cause)) })
      .finally(() => { if (!controller.signal.aborted) setLoading(false) })
    return () => { controller.abort(); ++current.current }
  }, [sessionId, revision])
  const download = async (name: string) => {
    if (operation.current) return
    operation.current = true; setBusy(true); setError('')
    const generation = current.current
    try {
      const blob = await api.sessions.downloadLog(sessionId, name)
      if (generation !== current.current) return
      const url = URL.createObjectURL(blob)
      const anchor = document.createElement('a')
      anchor.href = url; anchor.download = name; anchor.hidden = true
      document.body.appendChild(anchor); anchor.click(); anchor.remove()
      setTimeout(() => URL.revokeObjectURL(url), 0)
    } catch (cause) { if (generation === current.current) setError(errorMessage(cause)) }
    finally { operation.current = false; setBusy(false) }
  }
  return <AdvancedPanelFrame title={t("会话日志")} testId="session-logs-panel" onClose={onClose}>
    <p>{t("服务端记录终端输出；单次下载不超过 5MB。")}</p>
    <button type="button" className="session-modal-button" data-testid="session-logs-refresh" disabled={loading || busy} onClick={() => setRevision(value => value + 1)}>{t("刷新")}</button>
    {loading && <p role="status" data-testid="session-logs-loading">{t("加载中…")}</p>}
    {error && <p role="alert" data-testid="session-logs-error">{error}</p>}
    {!loading && !error && !logs.length && <p data-testid="session-logs-empty">{t("暂无会话日志。请在 SSH 会话的「高级」中启用会话日志，并重新连接后产生终端输出。")}</p>}
    <ul data-testid="session-logs-list">{logs.map(log => <li key={log.name} data-testid={`session-logs-item-${log.name}`}>
      <span>{log.name} · {log.size} {t('字节')} · {log.modTime}</span>
      <button type="button" className="session-modal-button" data-testid={`session-logs-download-${log.name}`} disabled={busy || loading} onClick={() => { void download(log.name) }}>{t("下载")}</button>
    </li>)}</ul>
  </AdvancedPanelFrame>
}
