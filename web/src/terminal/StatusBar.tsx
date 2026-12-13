// 终端底部状态栏：连接灯与浏览器到服务端 RTT 来自 WS store。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 编码选择只持久化偏好，本轮仍固定 UTF-8；无真实监控数据时显示 —。
import { useT } from '../lib/i18n'
import { useEffect, useState } from 'react'
import {
  IconConnectionConnected,
  IconConnectionConnecting,
  IconConnectionDisconnected,
  IconConnectionError,
  IconServerInfo,
} from '../icons'
import { useWorkspace, type ConnectionStatus } from '../sessions/store'
import EncodingSelect from './EncodingSelect'
import { formatMemory, formatPercent, useMetrics } from '../lib/metrics'
import { quickCommandsAPI, sendQuickCommand, subscribeQuickCommands, type QuickCommand } from '../lib/quickCommands'
import { errorMessage } from '../lib/api'

// 编码列表（顺序固定）
const ENCODINGS = ['utf-8', 'gbk', 'gb18030', 'hz-gb-2312', 'big5', 'euc-jp', 'iso-2022-jp', 'shift-jis']
import '../styles/statusbar.css'

interface Props {
  tabId: string
  title: string
  host?: string
  port?: number
  user?: string
  /** 服务器信息侧栏开关（由 TerminalView 持有，侧栏与按钮共享同一状态） */
  serverInfoOpen?: boolean
  onToggleServerInfo?: () => void
}

const statusLabels: Record<ConnectionStatus, string> = {
  connected: '已连接',
  connecting: '连接中…',
  disconnected: '未连接',
  error: '连接失败',
}
const statusIcons = {
  connected: IconConnectionConnected,
  connecting: IconConnectionConnecting,
  disconnected: IconConnectionDisconnected,
  error: IconConnectionError,
}

export default function StatusBar({ tabId, title, host, port, user, serverInfoOpen = false, onToggleServerInfo }: Props) {
  const t = useT()
  const status = useWorkspace((state) => state.connectionStates[tabId] ?? 'disconnected')
  const retryConnection = useWorkspace((state) => state.retryConnection)
  const latency = useWorkspace((state) => state.latencyByTab[tabId])
  const protocol = useWorkspace((state) => {
    const sessionId = state.tabs.find((tab) => tab.id === tabId)?.sessionId
    return state.sessions.find((session) => session.id === sessionId)?.protocol ?? 'ssh'
  })
  const isSsh = protocol === 'ssh'
  const { data: metrics } = useMetrics(tabId, isSsh)
  const [commands, setCommands] = useState<QuickCommand[]>([])
  useEffect(() => {
    let controller: AbortController | undefined
    const load = () => {
      controller?.abort()
      const current = new AbortController()
      controller = current
      setCommands([])
      quickCommandsAPI.list(current.signal).then(({ commands }) => {
        if (!current.signal.aborted) setCommands(commands)
      }).catch((error) => { if (!current.signal.aborted) setToast(errorMessage(error)) })
    }
    load()
    const unsubscribe = subscribeQuickCommands(load)
    return () => { unsubscribe(); controller?.abort() }
  }, [tabId])
  const [batchInput, setBatchInput] = useState('')
  const [quickCommand, setQuickCommand] = useState('')
  const [encoding, setEncoding] = useState(() => {
    try { return localStorage.getItem('termdeck.terminal.encoding') || 'utf-8' } catch { return 'utf-8' }
  })
  useEffect(() => {
    try { localStorage.setItem('termdeck.terminal.encoding', encoding) } catch { /* Storage may be disabled; terminal I/O remains UTF-8. */ }
  }, [encoding])
  const [toast, setToast] = useState('')

  // 批量输入/快捷命令回车后的轻提示，2s 自动消失
  useEffect(() => {
    if (!toast) return
    const timer = setTimeout(() => setToast(''), 2000)
    return () => clearTimeout(timer)
  }, [toast])

  const Icon = statusIcons[status]
  const info = `${host || '—'}:${port ?? '—'} · ${user || '—'}@${title || '—'}`
  const canConnect = status === 'disconnected' || status === 'error'
  const hint = status === 'connected' ? (latency === undefined ? '—' : `${latency}ms`)
    : status === 'connecting' ? t('正在建立 {protocol} 通道…', { protocol: protocol.toUpperCase() })
      : status === 'error' ? t("连接超时，点击重试") : t("点击连接")

  return (
    <div
      className="status-bar"
      data-testid="status-bar"
      data-status={status}
      // 已连接但延迟偏高时，灯条转琥珀黄慢呼吸，作为无弹窗的网络波动提示
      data-latency={status === 'connected' && latency !== undefined && latency > 300 ? 'high' : undefined}
    >
      <span className="status-bar-lightbar" data-testid="status-bar-lightbar" aria-hidden="true" />
      <span className="status-bar-state" role="status" aria-live="polite" aria-label={t('连接状态')}>
        <span className="status-bar-indicator" data-testid="status-bar-indicator" aria-hidden="true">
          <Icon />
        </span>
        <span data-testid="status-bar-text">{t(statusLabels[status])}</span>
      </span>
      <span className="status-bar-info" data-testid="status-bar-info" title={info}>{info}</span>

      {/* 右侧工具组：批量输入框 / 快捷命令框 / 编码选择 / 延迟 / CPU·RAM / 服务器信息侧栏 */}
      <span className="status-bar-spacer" aria-hidden="true" />
      <input
        className="status-bar-field"
        data-testid="status-bar-batch-input"
        type="text"
        placeholder={t("批量输入")}
        title={t("批量输入：向当前终端发送文本，回车执行")}
        aria-label={t("批量输入")}
        value={batchInput}
        onChange={(event) => setBatchInput(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === 'Enter' && batchInput.trim()) {
            if (!window.confirm(t('向当前终端发送此命令？'))) return
            const sent = sendQuickCommand(batchInput, useWorkspace.getState(), tabId)
            setToast(sent ? t("命令已发送（执行结果见终端）") : t("终端未连接，命令未发送"))
            if (sent) setBatchInput('')
          }
        }}
      />
      <input
        className="status-bar-field"
        data-testid="status-bar-quick-command"
        type="text"
        placeholder={t("快捷命令")}
        title={t("快捷命令：输入后回车执行")}
        aria-label={t("快捷命令")}
        value={quickCommand}
        list={`status-quick-commands-${tabId}`}
        onChange={(event) => setQuickCommand(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === 'Enter' && quickCommand.trim()) {
            const sent = sendQuickCommand(quickCommand, useWorkspace.getState(), tabId)
            setToast(sent ? t("命令已发送（执行结果见终端）") : t("终端未连接，命令未发送"))
            if (sent) setQuickCommand('')
          }
        }}
      />
      <datalist id={`status-quick-commands-${tabId}`}>
        {commands.map((command) => <option key={command.id} value={command.command}>{command.name}</option>)}
      </datalist>
      <EncodingSelect
        value={encoding}
        options={ENCODINGS}
        onChange={setEncoding}
        testId="status-bar-encoding"
        label={t("终端编码")}
      />
      {/* 延迟读数与 CPU/RAM 并排靠右，避免孤零零悬在中间 */}
      <span className="status-bar-metrics" data-testid="status-bar-metrics" title={t("浏览器↔TermDeck 往返延迟；CPU/RAM 为远端 SSH 采集值")}>
        {canConnect ? (
          <button className="status-bar-latency" data-testid="status-bar-hint" aria-label={t('延迟')} type="button"
            onClick={() => retryConnection(tabId)}>{hint}</button>
        ) : (
          <span className="status-bar-latency" data-testid="status-bar-hint" aria-label={t('延迟')}>{hint}</span>
        )}
        {isSsh && <span className="status-bar-cpuram" data-testid="status-bar-cpuram">
          <span>{t('CPU')}: {formatPercent(metrics?.cpuPercent)}</span>
          <span style={{ width: '28ch' }}>{t('RAM')}: {formatMemory(metrics?.memUsedBytes, metrics?.memTotalBytes)}</span>
        </span>}
      </span>
      {isSsh && <button className="status-bar-server-toggle" type="button" data-testid="status-bar-session-logs" aria-label={t("会话日志")} title={t("会话日志")} onClick={() => {
        const sessionId = useWorkspace.getState().tabs.find(tab => tab.id === tabId)?.sessionId
        if (sessionId) window.dispatchEvent(new CustomEvent('termdeck:session-logs', { detail: { sessionId } }))
      }}>{t("日志")}</button>}
      {toast && <span className="status-bar-toast" data-testid="status-bar-toast" role="status">{toast}</span>}
      {isSsh && <button className="status-bar-server-toggle" data-testid="status-bar-server-toggle" type="button"
        title={t("服务器信息")} aria-label={t("打开服务器信息侧栏")} aria-expanded={serverInfoOpen}
        aria-controls="server-info-panel" onClick={() => onToggleServerInfo?.()}>
        <IconServerInfo size={14} />
      </button>}
    </div>
  )
}
