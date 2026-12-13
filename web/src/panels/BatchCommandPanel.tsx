// 批量命令：明确选择目标并二次确认，仅以后端逐会话结果为准。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 命令正文不进入日志或持久化；不自动重试，防止重复执行。
import { useEffect, useRef, useState } from 'react'
import { api, errorMessage, type BatchResult, type SessionSummary } from '../lib/api'
import { useWorkspace } from '../sessions/store'
import { AdvancedPanelFrame } from './PortForwardPanel'
import { useT } from '../lib/i18n'
import './completion.css'

export function batchPayload(sessionIds: string[], command: string) {
  if (!sessionIds.length) throw new Error('请至少选择一个会话')
  if (!command.trim()) throw new Error('请输入命令')
  if (new TextEncoder().encode(command).length > 4096) throw new Error('命令不能超过 4KB')
  return { sessionIds: [...new Set(sessionIds)], command, confirm: true as const }
}
export default function BatchCommandPanel({ onClose }: { onClose: () => void }) {
  const t = useT()
  const visible = useWorkspace(state => state.sessions)
  const [all, setAll] = useState<SessionSummary[]>([])
  const [scope, setScope] = useState('view')
  const [group, setGroup] = useState('默认')
  const [selected, setSelected] = useState<string[]>([])
  const [command, setCommand] = useState('')
  const [confirmation, setConfirmation] = useState<ReturnType<typeof batchPayload> | null>(null)
  const [results, setResults] = useState<BatchResult[]>([])
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [loading, setLoading] = useState(true)
  const operation = useRef(false)
  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    api.sessions.list().then(result => { if (mounted.current) setAll(result.sessions) })
      .catch(cause => { if (mounted.current) setError(errorMessage(cause)) })
      .finally(() => { if (mounted.current) setLoading(false) })
    return () => { mounted.current = false }
  }, [])
  const candidates = scope === 'view' ? visible : scope === 'group' ? all.filter(session => (session.group || '默认') === group) : all
  const selectedIds = selected.filter(id => candidates.some(session => session.id === id))
  const send = async () => {
    if (!confirmation || operation.current) return
    operation.current = true; setBusy(true); setError('')
    const payload = confirmation
    setConfirmation(null)
    try {
      const result = await api.commands.batch(payload.sessionIds, payload.command, payload.confirm)
      if (mounted.current) setResults(result.results)
    } catch (cause) { if (mounted.current) setError(errorMessage(cause)) }
    finally { operation.current = false; if (mounted.current) setBusy(false) }
  }
  return <AdvancedPanelFrame title={t('批量命令')} testId="batch-panel" onClose={() => { if (!busy) onClose() }}>
    <fieldset disabled={busy} style={{ border: 0 }}>
      <label>{t("目标范围")}<select data-testid="batch-scope" value={scope} onChange={event => { setScope(event.target.value); setSelected([]); setConfirmation(null) }}>
        <option value="view">{t("当前视图")}</option><option value="group" disabled={loading}>{t("分组")}</option><option value="all" disabled={loading}>{t("全部会话")}</option>
      </select></label>
      {scope === 'group' && <select aria-label={t("目标分组")} data-testid="batch-group" value={group} onChange={event => { setGroup(event.target.value); setSelected([]); setConfirmation(null) }}>
        {[...new Set(['默认', ...all.map(session => session.group || '默认')])].map(name => <option key={name}>{name}</option>)}
      </select>}
      <button type="button" data-testid="batch-select-all" onClick={() => { setSelected(candidates.map(session => session.id)); setConfirmation(null) }}>{t("全选当前范围")}</button>
      <button type="button" data-testid="batch-select-none" onClick={() => { setSelected([]); setConfirmation(null) }}>{t("取消选择")}</button>
      <div data-testid="batch-targets" style={{ maxHeight: 180, overflow: 'auto' }}>{!candidates.length && <p role="status">{t('暂无可选会话')}</p>}{candidates.map(session => <label key={session.id} style={{ display: 'block' }}>
        <input type="checkbox" data-testid={`batch-session-${session.id}`} checked={selectedIds.includes(session.id)} onChange={event => { setSelected(ids => event.target.checked ? [...ids, session.id] : ids.filter(id => id !== session.id)); setConfirmation(null) }} />{session.name}（{session.group || '默认'}）
      </label>)}</div>
      <label>{t("命令")}<textarea data-testid="batch-command" value={command} onChange={event => { setCommand(event.target.value); setConfirmation(null) }} /></label>
      <p>{t("仅向已选择会话的活动终端发送，不自动连接；发送成功不代表命令执行成功。")}</p>
      <button type="button" data-testid="batch-review" onClick={() => { try { setConfirmation(batchPayload(selectedIds, command)); setError(''); setResults([]) } catch (cause) { setError(errorMessage(cause)) } }}>{t('发送')}</button>
      {confirmation && <div role="alertdialog" aria-label={t("确认批量命令")} data-testid="batch-confirmation">
        <p>{t('将向 {count} 个会话发送', { count: confirmation.sessionIds.length })}</p><pre>{confirmation.command}</pre>
        <button type="button" data-testid="batch-confirm" onClick={() => void send()}>{t("确认发送")}</button>
        <button type="button" data-testid="batch-cancel" onClick={() => setConfirmation(null)}>{t("返回修改")}</button>
      </div>}
    </fieldset>
    {busy && <p role="status" data-testid="batch-busy">{t("发送中…")}</p>}
    {error && <p role="alert" data-testid="batch-error">{error}</p>}
    <ul data-testid="batch-results">{results.map(result => <li key={result.sessionId} data-testid={`batch-result-${result.sessionId}`}>
      {all.find(session => session.id === result.sessionId)?.name ?? result.sessionId}：{result.ok ? t("成功（已发送）") : result.error === 'no_active_terminal' ? t("无活动终端") : `${t('失败：')}${result.error || t('未知错误')}`}
    </li>)}</ul>
  </AdvancedPanelFrame>
}
