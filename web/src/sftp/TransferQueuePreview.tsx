// 顶部工具栏的传输状态入口，按 SSH 会话保存展开状态并预览文件队列片段。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 面板状态存于会话 SFTP store，切换 SSH/SFTP 或标签后不丢失。
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { useT } from '../lib/i18n'
import { formatBytes1024, formatSpeed } from '../lib/bytes'
import { IconDelete, IconTransferPreview } from '../icons'
import type { SftpStore } from './sftpStore'
import { isActive } from './uploadQueue'
import { clearTransferHistory, removeTransferRecords, transferQueueFor, useTransferQueueSnapshot } from './useTransferQueue'
import { sftpTransferPreview } from './sftpStatus'
import './transfer-preview.css'

const stateLabels = { queued: '等待中', running: '传输中', paused: '已暂停', done: '已完成', failed: '失败', canceled: '已取消' }
function PlayIcon() {
  return <svg width="11" height="11" viewBox="0 0 12 12" aria-hidden="true"><path d="M3 2v8l7-4z" fill="currentColor" /></svg>
}
function PauseIcon() {
  return <svg width="11" height="11" viewBox="0 0 12 12" aria-hidden="true"><path d="M2.5 2h2.5v8H2.5zm4.5 0h2.5v8H7z" fill="currentColor" /></svg>
}

export default function TransferQueuePreview({ store, onOpenQueue }: { store: SftpStore; onOpenQueue: () => void }) {
  const t = useT()
  const open = store(state => state.transferPreviewOpen)
  const queue = transferQueueFor(store)
  const { tasks, processing } = useTransferQueueSnapshot(store)
  const button = useRef<HTMLButtonElement>(null), panel = useRef<HTMLDivElement>(null)
  const [position, setPosition] = useState({ top: 0, right: 0 })
  const [mounted, setMounted] = useState(open)
  const preview = sftpTransferPreview(tasks, 5)
  const hasHistory = tasks.some(task => !isActive(task.state))
  const hasQueued = tasks.some(task => task.state === 'queued')
  const clearHistory = () => {
    clearTransferHistory(store, queue, 'done')
    clearTransferHistory(store, queue, 'failed')
  }
  const removeTask = (task: (typeof tasks)[number]) => {
    if (!isActive(task.state)) { removeTransferRecords(store, queue, [task.id]); return }
    if (window.confirm(t('取消此传输并清理未完成的数据？'))) queue.cancel(task.id)
  }
  const startTask = (task: (typeof tasks)[number]) => {
    if (task.reselect) { onOpenQueue(); return }
    if (task.state === 'paused') queue.resume(task.id)
    else queue.retry(task.id)
  }
  useEffect(() => {
    if (open) { setMounted(true); return }
    if (!mounted) return
    const value = getComputedStyle(document.documentElement).getPropertyValue('--duration-popup-out').trim()
    const duration = Number.parseFloat(value)
    const delay = Number.isFinite(duration) ? duration * (value.endsWith('ms') ? 1 : 1000) : 100
    const timer = window.setTimeout(() => setMounted(false), delay)
    return () => window.clearTimeout(timer)
  }, [open, mounted])
  useLayoutEffect(() => {
    if (!open) return
    const update = () => {
      const rect = button.current?.getBoundingClientRect()
      if (rect) setPosition({ top: rect.bottom + 6, right: Math.max(4, window.innerWidth - rect.right) })
    }
    update()
    window.addEventListener('resize', update)
    return () => window.removeEventListener('resize', update)
  }, [open])
  useEffect(() => {
    if (!open) return
    const outside = (event: PointerEvent) => {
      if (!(event.target instanceof Element)) return
      // 切换 SSH/SFTP 分页不关闭会话级预览；其他外部点击按常规浮层关闭。
      if (event.target.closest('[data-testid^="view-tab-"]')) return
      if (!button.current?.contains(event.target) && !panel.current?.contains(event.target)) store.setState({ transferPreviewOpen: false })
    }
    const escape = (event: KeyboardEvent) => { if (event.key === 'Escape') store.setState({ transferPreviewOpen: false }) }
    document.addEventListener('pointerdown', outside, true)
    document.addEventListener('keydown', escape)
    return () => { document.removeEventListener('pointerdown', outside, true); document.removeEventListener('keydown', escape) }
  }, [open, store])
  return <>
    <button ref={button} type="button" className="pane-action-button pane-action-transfer-preview" data-testid="pane-toolbar-transfer-preview"
      title={t('传输状态预览')} aria-label={t('查看传输状态')} aria-haspopup="dialog" aria-expanded={open}
      onClick={() => store.setState({ transferPreviewOpen: !open })}>
      <IconTransferPreview size={18} />
      {preview.activeCount > 0 && <span className="pane-action-badge" data-testid="pane-toolbar-transfer-preview-count" aria-hidden="true">{preview.activeCount}</span>}
    </button>
    {mounted && createPortal(<div ref={panel} className={`pane-transfer-preview${open ? '' : ' is-closing'}`} role="dialog" aria-modal="false" aria-label={t('传输状态预览')}
      data-testid="pane-transfer-preview" style={{ top: position.top, right: position.right }}>
      <header><strong>{t('传输状态')}</strong><span>{preview.activeCount ? t('{count} 个活动任务', { count: preview.activeCount }) : t('暂无活动任务')}</span></header>
      <div className="pane-transfer-preview-controls" role="group" aria-label={t('队列控制')}>
        <button type="button" data-testid="pane-transfer-preview-start" disabled={!hasQueued || processing} title={t('开始处理队列')} aria-label={t('开始处理队列')} onClick={() => { if (hasQueued && !processing) queue.toggleProcessing() }}><PlayIcon /></button>
        <button type="button" data-testid="pane-transfer-preview-pause" disabled={!hasQueued || !processing} title={t('暂停处理队列')} aria-label={t('暂停处理队列')} onClick={() => { if (hasQueued && processing) queue.toggleProcessing() }}><PauseIcon /></button>
        <button type="button" data-testid="pane-transfer-preview-clear" disabled={!hasHistory} title={t('清除已完成和失败记录')} aria-label={t('清除已完成和失败记录')} onClick={clearHistory}><IconDelete size={13} /></button>
      </div>
      {preview.items.length ? <div className="pane-transfer-preview-list">{preview.items.map(task => {
        const active = isActive(task.state)
        const percent = Math.max(0, Math.min(100, task.progress ?? 0))
        const upload = task.direction === 'upload'
        return <div key={task.id} className="pane-transfer-preview-item" data-testid={`pane-transfer-preview-item-${task.id}`} data-state={task.state}>
          <span className={`direction ${upload ? 'upload' : 'download'}`} title={t(upload ? '上传' : '下载')} aria-label={t(upload ? '上传' : '下载')}>{upload ? '↑' : '↓'}</span>
          <div className="pane-transfer-preview-info">
            <div className="pane-transfer-preview-head"><span className="pane-transfer-preview-name" title={task.name}>{task.name}</span><span className="pane-transfer-preview-state">{t(stateLabels[task.state])}</span></div>
            <div className="pane-transfer-preview-progress" title={`${formatBytes1024(task.doneBytes)} / ${formatBytes1024(task.totalBytes)}`}>
              <span className="bar" aria-hidden="true"><span style={{ width: `${percent}%` }} /></span>
              <span>{active ? `${percent}%` : formatBytes1024(task.totalBytes)}</span>
              {task.state === 'running' && task.speedBytesPerSec != null &&
                <span className="pane-transfer-preview-speed" data-testid={`pane-transfer-preview-speed-${task.id}`}>{formatSpeed(task.speedBytesPerSec)}</span>}
            </div>
          </div>
          <div className="pane-transfer-preview-actions" role="group" aria-label={t('任务操作')}>
            {(task.state === 'paused' || ((task.state === 'failed' || task.state === 'canceled') && task.retryable)) &&
              <button type="button" data-testid={`pane-transfer-preview-start-${task.id}`} disabled={!!task.busy}
                title={task.reselect ? t('重新选择原文件') : task.state === 'paused' ? t('开始') : t('重试')}
                aria-label={task.reselect ? t('重新选择原文件') : task.state === 'paused' ? t('开始') : t('重试')}
                onClick={() => startTask(task)}><PlayIcon /></button>}
            {task.state === 'running' && task.resumable && !task.busy &&
              <button type="button" data-testid={`pane-transfer-preview-pause-${task.id}`} title={t('暂停')} aria-label={t('暂停')}
                onClick={() => queue.pause(task.id)}><PauseIcon /></button>}
            <button type="button" data-testid={`pane-transfer-preview-delete-${task.id}`} title={t('删除')} aria-label={t('删除')}
              onClick={() => removeTask(task)}><IconDelete size={13} /></button>
          </div>
        </div>
      })}</div> : <p className="pane-transfer-preview-empty" data-testid="pane-transfer-preview-empty">{t('文件队列为空')}</p>}
      <footer><button type="button" data-testid="pane-transfer-preview-open" onClick={() => { store.setState({ transferPreviewOpen: false }); onOpenQueue() }}>{t('查看完整文件队列')}</button></footer>
    </div>, document.body)}
  </>
}
