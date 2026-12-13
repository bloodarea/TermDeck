// 服务器信息侧栏：展示当前终端真实监控，未采集字段显示 —。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 调用方尚未传 tabId，必须从所属 pane 解析标签，不能用全局活动标签污染分屏。
import { useT } from '../lib/i18n'
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { formatBytes, formatMemory, formatPercent, formatUptime, metricsUnavailable, useMetrics } from '../lib/metrics'
import '../styles/server-info.css'

interface Props {
  open: boolean
  onClose: () => void
  host?: string
  port?: number
  user?: string
  tabId?: string
}

export default function ServerInfoPanel({ open, onClose, host, port, user, tabId }: Props) {
  const t = useT()
  const [mounted, setMounted] = useState(open)
  const [closing, setClosing] = useState(false)
  const anchor = useRef<HTMLSpanElement>(null)
  const [ownerTabId, setOwnerTabId] = useState<string | null>(null)
  useLayoutEffect(() => {
    const pane = anchor.current?.closest('.terminal-pane')
    const testId = pane?.getAttribute('data-testid')
    setOwnerTabId(testId?.startsWith('pane-') ? testId.slice(5) : null)
  }, [host, port, user])
  const snapshot = useMetrics(tabId ?? ownerTabId, open)
  const metrics = snapshot.data
  const unavailable = metricsUnavailable(snapshot)
  const memoryPercent = metrics?.memUsedBytes != null && metrics.memTotalBytes != null && metrics.memTotalBytes > 0
    ? metrics.memUsedBytes / metrics.memTotalBytes * 100 : null
  const barWidth = (value: number | null | undefined) => value == null ? '0%' : `${Math.max(0, Math.min(100, value))}%`

  useEffect(() => {
    if (open) { setMounted(true); setClosing(false); return }
    if (!mounted) return
    setClosing(true)
    const timer = setTimeout(() => { setMounted(false); setClosing(false) }, 180)
    return () => clearTimeout(timer)
  }, [open, mounted])

  // Stable anchor discovers the owning pane even before the animated panel mounts.
  return <><span ref={anchor} hidden aria-hidden="true" />{mounted && (
    <aside className={`server-info-panel${closing ? ' is-closing' : ''}`} id="server-info-panel"
      data-testid="server-info-panel" aria-label={t("服务器信息")} aria-hidden={closing || undefined}>
      <header className="server-info-head">
        <span className="server-info-title">
          {user ? `${user}@${host ?? ''}` : host ?? t('服务器信息')}{port ? `:${port}` : ''}
        </span>
        <button type="button" className="server-info-close" data-testid="server-info-close"
          title={t("关闭")} aria-label={t("关闭服务器信息")} onClick={onClose}>×</button>
      </header>
      <div className="server-info-body">
        {unavailable && <p data-testid="server-info-unavailable" role="status">{unavailable}</p>}
        <p className="server-info-uptime" data-testid="server-info-uptime">{t("服务器运行时长:")} {formatUptime(metrics?.uptimeSeconds)}</p>
        <p className="server-info-rate">
          <span className="server-info-down">{t("▼ 下载速度:")} {metrics?.netRxBps == null ? '—' : `${formatBytes(metrics.netRxBps)}/s`}</span>
          <span className="server-info-up">{t("▲ 上传速度:")} {metrics?.netTxBps == null ? '—' : `${formatBytes(metrics.netTxBps)}/s`}</span>
        </p>
        <p>{t("系统类型: —（接口未提供） · 平均负载:")} {metrics?.load1 ?? '—'}<br />{t("采集时间:")} {metrics?.collectedAt ?? '—'}</p>
        <div className="server-info-meter">
          <span className="server-info-meter-label">CPU:</span>
          <div className="server-info-bar"><span style={{ width: barWidth(metrics?.cpuPercent) }} /></div>
          <span className="server-info-meter-value">{formatPercent(metrics?.cpuPercent)}</span>
        </div>
        <div className="server-info-meter">
          <span className="server-info-meter-label">RAM:</span>
          <div className="server-info-bar"><span style={{ width: barWidth(memoryPercent) }} /></div>
          <span className="server-info-meter-value" style={{ flexBasis: 'auto', whiteSpace: 'nowrap' }} title={formatMemory(metrics?.memUsedBytes, metrics?.memTotalBytes)}>{formatMemory(metrics?.memUsedBytes, metrics?.memTotalBytes)}</span>
        </div>
        <h3 className="server-info-section">{t("磁盘使用情况")}</h3>
        <table className="server-info-table" data-testid="server-info-disks">
          <thead><tr><th>Filesystem</th><th>Size</th><th>Used</th><th>Avail</th><th>Use%</th><th>Mounted</th></tr></thead>
          <tbody>
            {!metrics?.disks?.length && <tr><td colSpan={6}>—</td></tr>}
            {metrics?.disks?.map((disk, index) => <tr key={`${disk.mount}-${index}`}>
              <td>—</td><td>{formatBytes(disk.totalBytes)}</td><td>{formatBytes(disk.usedBytes)}</td>
              <td>{formatBytes(disk.totalBytes != null && disk.usedBytes != null ? disk.totalBytes - disk.usedBytes : null)}</td>
              <td>{formatPercent(disk.totalBytes != null && disk.totalBytes > 0 && disk.usedBytes != null ? disk.usedBytes / disk.totalBytes * 100 : null)}</td><td>{disk.mount}</td>
            </tr>)}
          </tbody>
        </table>
      </div>
    </aside>
  )}</>
}
