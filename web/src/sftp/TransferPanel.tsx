// SFTP 底部传输队列、失败和成功记录。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 隐藏分区不卸载调度器；完成以服务端记录为准。
import { useEffect, useRef, useState } from 'react'
import { useT } from '../lib/i18n'
import { formatBytes1024, formatSpeed } from '../lib/bytes'
import { useSftpContext } from './sftpStore'
import { isActive, type QueueTask } from './uploadQueue'
import type { TransferQueue } from './useTransferQueue'
import QueueMenu from './QueueMenu'
import { useQueueDrop } from './useQueueDrop'
import { queueColumns } from './queueModel'
import './queue.css'

const tabs = { active: '队列的文件', failed: '传输失败', done: '成功的传输' }
type Tab = keyof typeof tabs
const keys = Object.keys(tabs) as Tab[]
const labels = { queued: '等待中', running: '传输中', paused: '已暂停', done: '已完成', failed: '失败', canceled: '已取消' }
const priorities = ['最低', '低', '普通', '高', '最高']

function QueueRow({ task, queue, onRetry, selected }: {task: QueueTask; queue: TransferQueue; onRetry: () => void; selected: boolean}) {
  const t = useT()
  const active = isActive(task.state)
  const upload = task.direction === 'upload'
  const picker = useRef<HTMLInputElement>(null)
  const label = task.pending && !queue.processing ? '队列已暂停' : task.sending
    ? task.doneBytes >= task.totalBytes ? '等待服务器确认' : '正在发送' : labels[task.state]
  return <tr data-testid={`sftp-transfer-task-${task.id}`} data-task={task.id} data-state={task.state} aria-selected={selected}>
    <td className="queue-align-start" title={task.localPath}>{task.localPath || task.name}</td>
    <td className={upload ? 'is-up' : 'is-down'} title={t(upload ? '上传' : '下载')} aria-label={t(upload ? '上传' : '下载')}>{upload ? '→' : '←'}</td>
    <td className="queue-align-start" title={task.remotePath}>{task.remotePath || task.name}</td>
    <td className="queue-speed-cell">
      {task.state === 'running' && task.speedBytesPerSec != null &&
        <span className="queue-speed" data-testid={`sftp-transfer-speed-${task.id}`}>{formatSpeed(task.speedBytesPerSec)}</span>}
    </td>
    <td title={formatBytes1024(task.totalBytes)}>{formatBytes1024(task.totalBytes)}</td>
    <td>{task.pending ? <select data-testid={`sftp-priority-${task.id}`} aria-label={`${t('优先级')} ${task.name}`}
      value={task.priority ?? 0} onChange={event => queue.setPriority(task.id, Number(event.target.value))}>
      {priorities.map((label, i) => <option key={label} value={i - 2}>{t(label)}</option>)}
    </select> : t(priorities[(task.priority ?? 0) + 2])}</td>
    <td><div className="queue-state">
      <span>{t(label)}</span>
      {(task.state === 'running' || task.state === 'paused') && <><progress max={Math.max(1, task.totalBytes)} value={task.doneBytes} aria-label={t('{name} 传输进度', {name: task.name})} />
        <span title={`${formatBytes1024(task.doneBytes)} / ${formatBytes1024(task.totalBytes)}`}>{task.progress}%</span></>}
      {task.error && <span className="queue-error" title={task.error} data-testid={`sftp-transfer-failure-${task.id}`}>{task.error}</span>}
      {task.resumable && task.state === 'running' && <button type="button" className="queue-icon-button" data-testid={`sftp-transfer-pause-${task.id}`} title={t('暂停')} aria-label={t('暂停')} disabled={task.busy} onClick={() => queue.pause(task.id)}>
        <svg viewBox="0 0 12 12" aria-hidden="true"><path d="M3 2h2v8H3zM7 2h2v8H7z" fill="currentColor" /></svg>
      </button>}
      {task.reselect && <input hidden type="file" ref={picker} data-testid={`sftp-transfer-reselect-${task.id}`} onChange={event => {
        const file = event.target.files?.[0]
        event.target.value = ''
        if (file) queue.resume(task.id, file)
      }} />}
      {task.state === 'paused' && <button type="button" data-testid={`sftp-transfer-resume-${task.id}`} disabled={task.busy}
        onClick={() => task.reselect ? picker.current?.click() : queue.resume(task.id)}>{t(task.reselect ? '重新选择原文件' : '继续')}</button>}
      {active ? <button type="button" className="queue-icon-button" disabled={task.busy} data-testid={`sftp-transfer-cancel-${task.id}`} title={t('取消')} aria-label={t('取消传输 {name}', {name: task.name})}
        onClick={() => queue.cancel(task.id)}><svg viewBox="0 0 12 12" aria-hidden="true"><path d="M2.5 2.5l7 7m0-7l-7 7" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" /></svg></button> : task.retryable && task.state !== 'done' &&
        <button type="button" data-testid={`sftp-transfer-retry-${task.id}`} aria-label={`${t('重试')} ${task.name}`} onClick={onRetry}>{t('重试')}</button>}
    </div></td>
  </tr>
}

export default function TransferPanel({ queue }: {queue: TransferQueue}) {
  const t = useT()
  const store = useSftpContext()
  const error = store(state => state.transferError)
  const refresh = store(state => state.refreshTransfers)
  const [tab, setTab] = useState<Tab>('active')
  const { dropProps, dragging, scanning, error: dropError, clearError } = useQueueDrop(queue)
  const [menu, setMenu] = useState<{ x: number; y: number }>()
  const [selection, setSelection] = useState<string[]>([])
  const anchor = useRef('')
  const panel = useRef<HTMLElement>(null)
  const target = store(s => dragging === 'download' ? s.localPath : s.remotePath)
  useEffect(() => { setMenu(undefined); setSelection([]); anchor.current = '' }, [tab])
  useEffect(() => { if (dragging) setMenu(undefined) }, [dragging])
  const lastCount = useRef(queue.activeCount)
  useEffect(() => {
    if (queue.activeCount > lastCount.current) setTab('active')
    lastCount.current = queue.activeCount
  }, [queue.activeCount])
  const groups: Record<Tab, QueueTask[]> = {active: [], failed: [], done: []}
  for (const task of queue.tasks) groups[isActive(task.state) ? 'active' : task.state === 'done' ? 'done' : 'failed'].push(task)
  groups.active.sort((a, b) => Number(!!a.pending) - Number(!!b.pending) || (b.priority ?? 0) - (a.priority ?? 0))
  const rows = groups[tab], selected = new Set(selection)
  const selectAll = () => setSelection(rows.map(row => row.id))
  const rowAt = (target: EventTarget) => (target as Element).closest<HTMLElement>('tr[data-task]')?.dataset.task
  return <section ref={panel} className="sftp-queue" data-testid="sftp-transfer-panel" aria-label={t('传输任务')}>
    {error && <div className="queue-error" role="alert" data-testid="sftp-transfer-error">{error}</div>}
    {dropError && <div className="queue-error" role="alert" data-testid="sftp-drop-error" title={dropError}><button data-testid="sftp-drop-dismiss" aria-label={t('关闭')} onClick={clearError}>×　</button>{dropError}</div>}
    {(dragging || scanning) && <div className="sf-drop-hint" role="status" data-testid="sftp-queue-drop-hint">{scanning ? t('正在读取拖入的文件和目录…') : t(dragging === 'download' ? '释放以下载到 {path}' : '释放以上传到 {path}', { path: target })}</div>}
    <div {...dropProps} className="queue-scroll" data-testid="sftp-queue-drop" role="tabpanel" tabIndex={0} aria-label={t(tabs[tab])}
      onClick={e => {
        if ((e.target as Element).closest('select,button,input')) return
        const id = rowAt(e.target)
        if (!id) { setSelection([]); return }
        const index = rows.findIndex(row => row.id === id), start = rows.findIndex(row => row.id === anchor.current)
        if (e.shiftKey && start >= 0) setSelection(rows.slice(Math.min(index, start), Math.max(index, start) + 1).map(row => row.id))
        else { anchor.current = id; setSelection(e.ctrlKey || e.metaKey ? selected.has(id) ? selection.filter(key => key !== id) : [...selection, id] : [id]) }
      }} onKeyDown={e => {
        if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'a') { e.preventDefault(); selectAll() }
      }} onContextMenu={e => {
        e.preventDefault(); e.stopPropagation()
        const id = rowAt(e.target)
        if (!id || !selected.has(id)) setSelection(id ? [id] : [])
        if (id) anchor.current = id
        setMenu({ x: e.clientX, y: e.clientY })
      }}>
      <table>
        <colgroup>{queueColumns.map(column => <col key={column.title} />)}</colgroup>
        <thead><tr>{queueColumns.map(column => <th key={column.title} scope="col" className={`queue-align-${column.align}`}>{t(column.title)}</th>)}</tr></thead>
        <tbody>{rows.map(task => <QueueRow key={task.id} task={task} selected={selected.has(task.id)} queue={queue} onRetry={() => { queue.retry(task.id); setTab('active') }} />)}</tbody>
      </table>
      {!rows.length && tab === 'active' && !dragging && !scanning && <div className="sf-queue-empty">{t('将文件或文件夹拖到此处加入队列')}</div>}
    </div>
    {menu && <QueueMenu {...menu} tab={tab} rows={rows} selected={rows.filter(row => selected.has(row.id))} queue={queue} selectAll={selectAll} refresh={refresh} close={() => setMenu(undefined)}
      reselect={id => panel.current?.querySelector<HTMLInputElement>(`[data-testid="sftp-transfer-reselect-${CSS.escape(id)}"]`)?.click()} />}
    <footer><div role="tablist" aria-label={t('传输任务')}>
      {keys.map(key => <button type="button" key={key} role="tab" aria-selected={tab === key} data-testid={`sftp-transfer-tab-${key}`}
        onClick={() => setTab(key)}>{t(tabs[key])}{groups[key].length > 0 && ` (${groups[key].length})`}</button>)}
    </div>
    <button type="button" data-testid="sftp-transfer-refresh" title={t('刷新任务')} aria-label={t('刷新任务')} onClick={() => void refresh()}>↻</button>
    {tab !== 'active' && <button type="button" data-testid={`sftp-transfer-clear-${tab}`} disabled={!groups[tab].length}
      onClick={() => queue.clear(tab)}>{t(tab === 'done' ? '清空已完成' : '清空失败记录')}</button>}
    </footer>
  </section>
}
