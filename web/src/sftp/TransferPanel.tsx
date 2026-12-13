// SFTP 传输队列的完成计数与可收起任务面板。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 字节与状态来自后端 REST/WS；隐藏本组件不会中断传输。
import { useT } from '../lib/i18n'
import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { useSftpContext } from './sftpStore'
import '../styles/sftp-menu.css'

export function TransferCount() {
  const t = useT()
  const useSftpStore = useSftpContext()
  const transfers = useSftpStore((state) => state.transfers)
  const done = transfers.filter((task) => task.status === 'done').length
  return <span data-testid="sftp-transfer-count" aria-label={t("已完成 {done} 个，共 {total} 个传输任务", { done, total: transfers.length })}>{done} / {transfers.length}</span>
}

const labels = { queued: '等待中', running: '传输中', done: '已完成', failed: '失败', canceled: '已取消' }

export default function TransferPanel() {
  const t = useT()
  const useSftpStore = useSftpContext()
  const error = useSftpStore((state) => state.transferError)
  const refresh = useSftpStore((state) => state.refreshTransfers)
  const open = useSftpStore((state) => state.transferPanelOpen)
  const transfers = useSftpStore((state) => state.transfers)
  const close = useSftpStore((state) => state.closeTransferPanel)
  const cancel = useSftpStore((state) => state.cancelTransfer)
  const clearDone = useSftpStore((state) => state.clearDone)
  const [mounted, setMounted] = useState(open)
  const panel = useRef<HTMLElement>(null)
  const closeButton = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (open) { setMounted(true); return }
    const duration = getComputedStyle(document.documentElement).getPropertyValue('--duration-modal-out').trim()
    const value = Number.parseFloat(duration)
    const timer = window.setTimeout(() => setMounted(false), Number.isFinite(value) ? value * (duration.endsWith('ms') ? 1 : 1000) : 150)
    return () => window.clearTimeout(timer)
  }, [open])
  useEffect(() => {
    if (!open || !mounted) return
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null
    closeButton.current?.focus()
    const keydown = (event: KeyboardEvent) => { if (event.key === 'Escape') { event.preventDefault(); close() } }
    const outside = (event: PointerEvent) => {
      if (event.target instanceof Element && !panel.current?.contains(event.target) && !event.target.closest('[data-testid="sftp-transfer-toggle"], [aria-controls="sftp-transfer-panel"]')) close()
    }
    document.addEventListener('keydown', keydown)
    document.addEventListener('pointerdown', outside)
    return () => {
      document.removeEventListener('keydown', keydown)
      document.removeEventListener('pointerdown', outside)
      if (previous?.isConnected && panel.current?.contains(document.activeElement)) previous.focus()
    }
  }, [open, mounted, close])
  if (!open && !mounted) return null
  return createPortal(<section id="sftp-transfer-panel" ref={panel} inert={!open} role="region" aria-labelledby="sftp-transfer-title"
    className={`sftp-transfer-panel${open ? '' : ' is-closing'}`} data-testid="sftp-transfer-panel">
    <header className="sftp-transfer-header"><h2 id="sftp-transfer-title">{t("传输任务")}</h2>
      <span aria-label={t("已完成数 / 总数")}>{transfers.filter((task) => task.status === 'done').length} / {transfers.length}</span>
      <button ref={closeButton} type="button" data-testid="sftp-transfer-close" aria-label={t("关闭传输任务")} onClick={close}>×</button>
    </header>
    {error && <p data-testid="sftp-transfer-error" role="alert">{error}</p>}
    <div className="sftp-transfer-list">
      {!transfers.length && <p className="sftp-transfer-empty" data-testid="sftp-transfer-empty">{t("暂无传输任务")}</p>}
      {transfers.map((task) => <article className={`sftp-transfer-task is-${task.status}`} key={task.id} data-testid={`sftp-transfer-task-${task.id}`}>
        <div className="sftp-transfer-task-heading"><span className="sftp-transfer-direction" aria-label={task.direction === 'upload' ? t("上传") : t("下载")}>{task.direction === 'upload' ? '↑' : '↓'}</span>
          <strong title={task.name}>{task.name}</strong>
          <button type="button" data-testid={`sftp-transfer-cancel-${task.id}`} aria-label={t("取消传输 {name}", { name: task.name })}
            title={t("取消后由后端停止任务并清理临时文件")} disabled={task.status !== 'running' && task.status !== 'queued'} onClick={() => { void cancel(task.id).catch(() => { /* store exposes the readable error */ }) }}>{t("取消")}</button>
        </div>
        <progress className="sftp-transfer-progress" max={Math.max(1, task.totalBytes)} value={task.doneBytes} aria-label={t("{name} 传输进度", { name: task.name })} />
        <div className="sftp-transfer-task-status"><span>{t(labels[task.status])}</span><span>{task.doneBytes.toLocaleString()} / {task.totalBytes.toLocaleString()} B（{task.progress}%）</span></div>
        {task.error && <p data-testid={`sftp-transfer-failure-${task.id}`} role="alert">{task.error}</p>}
      </article>)}
    </div>
    <footer className="sftp-transfer-footer"><small>{t("服务端真实传输")}</small><button type="button" data-testid="sftp-transfer-refresh" onClick={() => void refresh()}>{t("刷新任务")}</button><button type="button" data-testid="sftp-transfer-clear-done"
      disabled={!transfers.some((task) => task.status === 'done')} onClick={clearDone}>{t("清空已完成")}</button></footer>
  </section>, document.body)
}
