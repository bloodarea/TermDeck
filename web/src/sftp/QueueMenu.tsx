// 传输队列的右键菜单，操作范围由当前页签和选中任务决定。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 移除记录不删除文件，取消传输必须显式确认。
import { useLayoutEffect, useRef } from 'react'
import { createPortal } from 'react-dom'
import { useT } from '../lib/i18n'
import type { QueueTask } from './uploadQueue'
import type { TransferQueue } from './useTransferQueue'

interface Props {
  x: number; y: number; tab: 'active' | 'failed' | 'done'; queue: TransferQueue
  rows: QueueTask[]; selected: QueueTask[]; close: () => void; selectAll: () => void
  refresh: () => void; reselect: (id: string) => void
}
export default function QueueMenu({ x, y, tab, queue, rows, selected, close, selectAll, refresh, reselect }: Props) {
  const t = useT(), ref = useRef<HTMLDivElement>(null)
  const dismiss = useRef(close)
  dismiss.current = close
  useLayoutEffect(() => {
    const node = ref.current!
    const bounds = node.getBoundingClientRect()
    node.style.left = `${Math.max(2, Math.min(x, innerWidth - bounds.width - 2))}px`
    node.style.top = `${Math.max(2, Math.min(y, innerHeight - bounds.height - 2))}px`
    const hide = () => dismiss.current()
    const outside = (e: PointerEvent) => { if (!node.contains(e.target as Node)) hide() }
    const buttons = () => Array.from(node.querySelectorAll<HTMLButtonElement>('button:not(:disabled)'))
    const key = (e: KeyboardEvent) => {
      if (e.key === 'Escape' || e.key === 'Tab') { hide(); return }
      if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) return
      e.preventDefault()
      const all = buttons(), i = all.indexOf(document.activeElement as HTMLButtonElement)
      all[e.key === 'Home' ? 0 : e.key === 'End' ? all.length - 1 : (i + (e.key === 'ArrowDown' ? 1 : -1) + all.length) % all.length]?.focus()
    }
    buttons()[0]?.focus({ preventScroll: true })
    document.addEventListener('pointerdown', outside, true)
    document.addEventListener('keydown', key)
    window.addEventListener('resize', hide)
    window.addEventListener('blur', hide)
    return () => {
      document.removeEventListener('pointerdown', outside, true)
      document.removeEventListener('keydown', key)
      window.removeEventListener('resize', hide)
      window.removeEventListener('blur', hide)
    }
  }, [x, y])
  const action = (key: string, label: string, run: () => void, disabled = false, checked?: boolean) =>
    <button key={key} type="button" role={checked === undefined ? 'menuitem' : 'menuitemcheckbox'} aria-checked={checked} disabled={disabled}
      data-testid={`sftp-queue-menu-${key}`} onClick={() => { close(); run() }}><span>{checked ? '✓' : ''}</span>{t(label)}</button>
  const pending = selected.filter(row => row.pending)
  const paused = selected.filter(row => row.state === 'paused' && !row.busy)
  const running = selected.filter(row => row.state === 'running' && row.resumable && !row.busy)
  const ids = selected.map(row => row.id)
  const stop = (all: boolean) => {
    if (!window.confirm(t('确定取消 {count} 个传输任务并清理未完成的数据？', { count: all ? rows.length : selected.length }))) return
    if (all) {
      const wasProcessing = queue.processing
      if (wasProcessing) queue.toggleProcessing()
      queue.stopAll()
      if (wasProcessing) queue.toggleProcessing()
    }
    else ids.forEach(queue.cancel)
  }
  return createPortal(<div className="sf-queue-menu" role="menu" aria-label={t('传输队列操作')} data-testid="sftp-queue-menu" ref={ref} onContextMenu={e => e.preventDefault()}>
    {action('process', '处理队列', queue.toggleProcessing, false, queue.processing)}
    {action('select-all', '全选', selectAll, !rows.length)}
    <hr />
    {tab === 'active' ? <>
      {action('pause', '暂停选中的传输', () => running.forEach(row => queue.pause(row.id)), !running.length)}
      {action('resume', paused.some(row => row.reselect) ? '重新选择原文件' : '继续选中的传输', () => paused.forEach(row => row.reselect ? reselect(row.id) : queue.resume(row.id)), !paused.length || (paused.length > 1 && paused.some(row => row.reselect)))}
      {action('remove', '移除选中的任务', () => stop(false), !ids.length)}
      {action('stop-all', '停止并移除全部任务', () => stop(true), !rows.length)}
      <hr />
      <div className="sf-priority-label">{t('优先级')}</div>
      {['最低', '低', '普通', '高', '最高'].map((label, i) => action(`priority-${i}`, label, () => pending.forEach(row => queue.setPriority(row.id, i - 2)), !pending.length, !!pending.length && pending.every(row => (row.priority ?? 0) === i - 2)))}
    </> : <>
      {action('requeue', '重置并重新排队所选文件', () => queue.repeat(ids), !selected.length || !selected.every(row => row.repeatable))}
      {action('requeue-all', '重新排队所有可重试文件', () => queue.repeat(rows.map(row => row.id)), !rows.some(row => row.repeatable))}
      {action('remove', '移除选中的记录', () => queue.remove(ids), !ids.length)}
      {action('clear', '移除全部记录', () => queue.clear(tab), !rows.length)}
    </>}
    <hr />{action('refresh', '刷新任务', refresh)}
  </div>, document.body)
}
