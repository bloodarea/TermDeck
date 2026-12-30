// SFTP 页签的专属底栏，复用全局 status-bar 外壳但只显示文件与队列状态。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 不显示终端的批量输入、编码或 CPU/RAM 控件，这些属于 SSH 终端状态栏。
import { useT } from '../lib/i18n'
import { formatBytes1024, formatSpeed } from '../lib/bytes'
import { useWorkspace } from '../sessions/store'
import {
  IconConnectionConnected, IconConnectionConnecting, IconConnectionDisconnected, IconConnectionError,
} from '../icons'
import { getSessionSftpStore, type SftpStore } from './sftpStore'
import { displayLocal } from './browse'
import { useLocalRoot } from './useLocalRoot'
import { isActive } from './uploadQueue'
import { useTransferQueueSnapshot } from './useTransferQueue'
import { sftpConnectionState, sftpTransferActivity, type SftpConnectionTone } from './sftpStatus'
import '../styles/statusbar.css'
import './sftp-status.css'

const labels: Record<SftpConnectionTone, string> = {
  connected: '已连接', connecting: '连接中…', disconnected: '未连接', error: '连接失败',
}
const icons = {
  connected: IconConnectionConnected, connecting: IconConnectionConnecting,
  disconnected: IconConnectionDisconnected, error: IconConnectionError,
}

function ActiveSftpStatus({ store }: { store: SftpStore }) {
  const t = useT()
  const loadingRemote = store(state => state.loading.remote)
  const remoteError = store(state => state.errors.remote)
  const detached = store(state => state.detached)
  const sessionId = store(state => state.sessionId)
  const localPath = store(state => state.localPath)
  const remotePath = store(state => state.remotePath)
  const localRoot = useLocalRoot(sessionId, true)
  const localAddress = displayLocal(localRoot, localPath)
  const compare = store(state => state.compare)
  const anchors = store(state => state.anchors)
  const { tasks, processing } = useTransferQueueSnapshot(store)
  const status = sftpConnectionState({ loadingRemote, remoteError, detached, sessionId })
  const Icon = icons[status]
  const active = tasks.filter(task => isActive(task.state))
  const pendingBytes = active.reduce((total, task) => total + Math.max(0, task.totalBytes - task.doneBytes), 0)
  const activity = sftpTransferActivity(tasks)
  const uploadSpeed = tasks.filter(task => task.state === 'running' && task.direction === 'upload').reduce((sum, task) => sum + (task.speedBytesPerSec ?? 0), 0)
  const downloadSpeed = tasks.filter(task => task.state === 'running' && task.direction === 'download').reduce((sum, task) => sum + (task.speedBytesPerSec ?? 0), 0)
  return <div className="status-bar sftp-status-bar" data-testid="sftp-status-bar" data-status={status}>
    <span className="status-bar-lightbar" data-testid="sftp-status-lightbar" aria-hidden="true" />
    <span className="status-bar-state" role="status" aria-live="polite" aria-label={t('连接状态')}>
      <span className="status-bar-indicator" data-testid="sftp-status-indicator" aria-hidden="true"><Icon /></span>
      <span data-testid="sftp-status-connection">{t(labels[status])}</span>
    </span>
    <span className="sftp-status-paths" data-testid="sftp-status-paths" title={`${localAddress} ↔ ${remotePath}`}>
      <span data-testid="sftp-status-local" title={localAddress}>{t('本地：{path}', { path: localAddress })}</span>
      <span aria-hidden="true">↔</span>
      <span data-testid="sftp-status-remote" title={remotePath}>{t('远程：{path}', { path: remotePath })}</span>
    </span>
    <span className="status-bar-spacer" aria-hidden="true" />
    {compare && <span className="sftp-status-badge" data-testid="sftp-status-compare">{t('目录比较（名称和大小）')}</span>}
    {anchors && <span className="sftp-status-badge" data-testid="sftp-status-sync">{t('同步浏览')}</span>}
    <span className="sftp-status-queue" data-testid="sftp-status-queue">
      {!processing && <>{t('队列已暂停')}　</>}
      {active.length ? t('队列 {count} 项，剩余 {bytes}', { count: active.length, bytes: formatBytes1024(pendingBytes) }) : t('队列为空')}
    </span>
    {(uploadSpeed > 0 || downloadSpeed > 0) && <span className="sftp-status-speed" data-testid="sftp-status-speed">
      {uploadSpeed > 0 && <span data-testid="sftp-status-speed-upload" title={t('上传')} aria-label={t('上传')}>↑ {formatSpeed(uploadSpeed)}</span>}
      {downloadSpeed > 0 && <span data-testid="sftp-status-speed-download" title={t('下载')} aria-label={t('下载')}>↓ {formatSpeed(downloadSpeed)}</span>}
    </span>}
    <span className="sftp-status-transfer" data-testid="sftp-status-transfer">
      {(['download', 'upload'] as const).map(direction => <span key={direction} data-testid={`sftp-status-transfer-${direction}`}
        title={t(direction === 'upload' ? '上传' : '下载')} aria-label={t(direction === 'upload' ? '上传' : '下载')}
        className={activity[direction] ? direction : ''} />)}
    </span>
  </div>
}

export default function SftpStatusBar({ sessionId }: { sessionId: string }) {
  const t = useT()
  const protocol = useWorkspace(state => state.sessions.find(session => session.id === sessionId)?.protocol ?? 'ssh')
  if (!sessionId || protocol !== 'ssh') {
    return <div className="status-bar sftp-status-bar" data-testid="sftp-status-bar" data-status="disconnected">
      <span className="status-bar-lightbar" aria-hidden="true" />
      <span className="status-bar-state" role="status"><span className="status-bar-indicator" aria-hidden="true"><IconConnectionDisconnected /></span>
        <span data-testid="sftp-status-connection">{t(sessionId ? '该会话不支持 SFTP' : '请先选择 SSH 会话')}</span></span>
    </div>
  }
  return <ActiveSftpStatus store={getSessionSftpStore(sessionId)} />
}
