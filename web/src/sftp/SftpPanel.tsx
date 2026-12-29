// 文件工作区：会话工具、消息日志、双侧站点、传输队列和状态栏。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 断开仅停止该文件视图浏览，不关闭同一连接上的终端和转发。
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import type { MouseEvent } from 'react'
import { useT } from '../lib/i18n'
import { useSftpContext, type SftpSide } from './sftpStore'
import SftpPane, { type SftpContextMenuHandler, type SftpEntry } from './SftpPane'
import { counterpart } from './browse'
import { captureDrop } from './dropModel'
import ToolIcon, { type ToolName } from './ToolIcon'
import FindFiles from './FindFiles'
import ParameterButton from './UploadMenu'
import TransferTools from './TransferTools'
import TransferPanel from './TransferPanel'
import { useTransferQueue } from './useTransferQueue'
import '../styles/sftp.css'
import './workspace.css'

export interface SftpPanelProps {
  localEntries?: SftpEntry[]
  remoteEntries?: SftpEntry[]
  onContextMenu?: SftpContextMenuHandler
}
function Divider({ name, value, change, min, max }: { name: 'log' | 'sites' | 'queue'; value: number; change: (n: number) => void; min: number; max: number }) {
  const horizontal = name !== 'sites'
  const clamp = (n: number) => change(Math.max(min, Math.min(max, n)))
  const start = useRef({ pos: 0, size: 0 })
  return <div className="sf-divider" role="separator" tabIndex={0} aria-label={name} data-testid={`sftp-divider-${name}`}
    aria-valuenow={Math.round(value)} aria-valuemin={min} aria-valuemax={max} aria-orientation={horizontal ? 'horizontal' : 'vertical'}
    onPointerDown={e => { start.current = { pos: horizontal ? e.clientY : e.clientX, size: value }; e.currentTarget.setPointerCapture(e.pointerId) }}
    onPointerMove={e => {
      if (!e.currentTarget.hasPointerCapture(e.pointerId)) return
      const box = e.currentTarget.parentElement!.getBoundingClientRect()
      const delta = (horizontal ? e.clientY : e.clientX) - start.current.pos
      clamp(start.current.size + (name === 'queue' ? -1 : 1) * delta * 100 / (horizontal ? box.height : box.width))
    }} onKeyDown={e => {
      if (!['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight'].includes(e.key)) return
      e.preventDefault(); clamp(value + (name === 'queue' ? -2 : 2) * (['ArrowUp', 'ArrowLeft'].includes(e.key) ? -1 : 1))
    }} />
}

export default function SftpPanel({ localEntries, remoteEntries, onContextMenu }: SftpPanelProps) {
  const t = useT(), store = useSftpContext(), queue = useTransferQueue()
  const open = store(s => s.transferPanelOpen), detached = store(s => s.detached)
  const errors = store(s => s.errors), loading = store(s => s.loading)
  const [trees, setTrees] = useState({ local: true, remote: true })
  const [log, setLog] = useState(true)
  const [filter, setFilter] = useState<string | null>(null), [find, setFind] = useState(false)
  const compare = store(state => state.compare), anchors = store(state => state.anchors)
  const setCompare = (value: boolean) => store.setState({ compare: value })
  const setAnchors = (value: Record<SftpSide, string> | null) => store.setState({ anchors: value })
  const [logSize, setLogSize] = useState(11), [queueSize, setQueueSize] = useState(26), [split, setSplit] = useState(50)
  const [selection, setSelection] = useState<Record<SftpSide, SftpEntry[]>>({ local: [], remote: [] })
  const select = useCallback((side: SftpSide, rows: SftpEntry[]) => setSelection(old => old[side] === rows ? old : { ...old, [side]: rows }), [])
  const [messages, setMessages] = useState<{ text: string; error: boolean }[]>([])
  const logView = useRef<HTMLDivElement>(null)
  const note = useCallback((text: string, error = false) => setMessages(old => [...old.slice(-299), { text, error }]), [])
  useLayoutEffect(() => {
    store.setState({ enqueue: queue.enqueueEntries })
    return () => { if (store.getState().enqueue === queue.enqueueEntries) store.setState({ enqueue: undefined }) }
  }, [store, queue.enqueueEntries])
  useLayoutEffect(() => store.subscribe((s, prev) => {
    for (const side of ['local', 'remote'] as const) {
      if (s.loading[side] === prev.loading[side] || s.detached && side === 'remote') continue
      const label = t(side === 'local' ? '本地站点' : '远程站点')
      const path = side === 'local' ? s.localPath : s.remotePath
      if (s.errors[side]) note(`${label}   ${s.errors[side]}`, true)
      else note(`${label}   ${s.loading[side] ? t('正在读取目录…') : t('目录列表读取成功') + '   ' + path}`)
    }
  }), [store, t, note])
  const previous = useRef(new Map<string, string>())
  useEffect(() => {
    const labels = { queued: '等待中', running: '传输中', paused: '已暂停', done: '已完成', canceled: '已取消', failed: '传输失败' }
    for (const task of queue.tasks) {
      if (previous.current.get(task.transferId) === task.state || previous.current.get(task.id) === task.state) continue
      note(`${t(task.direction === 'upload' ? '上传' : '下载')}   ${task.name}   ${t(labels[task.state])} ${task.error ?? ''}`, task.state === 'failed')
    }
    previous.current = new Map(queue.tasks.flatMap(task => [[task.id, task.state], [task.transferId, task.state]] as const))
  }, [queue.tasks, note, t])
  useLayoutEffect(() => { const node = logView.current; if (node) node.scrollTop = node.scrollHeight }, [messages, log])
  const navigate = useCallback(async (side: SftpSide, path: string) => {
    const state = store.getState(), other = side === 'local' ? 'remote' : 'local'
    const target = anchors && counterpart(path, anchors[side], anchors[other])
    await state.navigate(side, path)
    const now = store.getState()
    if (!anchors || now.errors[side] || now.loading[side] || (side === 'local' ? now.localPath : now.remotePath) !== path) return
    if (target) await now.navigate(other, target)
    if (!target || store.getState().errors[other]) { setAnchors(null); note(t('已停止同步浏览'), true) }
  }, [store, anchors, note, t])
  const usable = !detached && !errors.remote
  const tool = (name: ToolName, label: string, action: (e: MouseEvent<HTMLButtonElement>) => void, pressed?: boolean, disabled = false) =>
    <button type="button" key={name} data-testid={`sftp-tool-${name}`} title={t(label)} aria-label={t(label)} aria-pressed={pressed} onClick={action} disabled={disabled}><ToolIcon name={name} /></button>
  const files = (side: SftpSide) => selection[side].filter(e => e.name !== '..')
  const onTransfer = queue.enqueueEntries
  const common = { onContextMenu, onTransfer, filter: filter ?? '', compare, onNavigate: navigate, onSelectionChange: select }
  return <div className="sftp-panel sf-work" data-testid="sftp-panel">
    <div className="sf-tools" role="toolbar" aria-label={t('文件传输')}>
      {tool('log', '显示消息日志', () => setLog(!log), log)}
      {tool('local', '显示本地目录树', () => setTrees({ ...trees, local: !trees.local }), trees.local)}
      {tool('remote', '显示远程目录树', () => setTrees({ ...trees, remote: !trees.remote }), trees.remote)}
      {tool('queue', '显示传输队列', store.getState().toggleTransferPanel, open)}<i />
      {tool('refresh', '刷新', () => { void store.getState().refresh('local'); if (!detached) void store.getState().refresh('remote'); void store.getState().refreshTransfers() })}
      {tool('process', queue.processing ? '暂停处理后续任务' : '继续处理队列', queue.toggleProcessing, queue.processing)}
      {tool('stop', '取消所有传输', () => { if (window.confirm(t('确定取消所有等待中和传输中的任务？'))) queue.stopAll() }, undefined, !queue.activeCount)}
      <i />
      {tool('filter', '文件名过滤器', () => setFilter(filter === null ? '' : null), filter !== null)}
      {tool('compare', '目录比较（名称和大小）', () => setCompare(!compare), compare, !usable && !compare)}
      {tool('sync', '同步浏览', () => { const s = store.getState(); setAnchors(anchors ? null : { local: s.localPath, remote: s.remotePath }) }, !!anchors, !usable && !anchors)}
      {tool('search', '搜索文件', () => setFind(true))}<i />
      <TransferTools disabled={!usable || loading.remote} local={files('local')} remote={files('remote')}
        upload={entries => queue.transfer({ entries })} uploadSelected={entries => onTransfer('local', entries)} download={queue.downloadNative} />
      <i /><ParameterButton queue={queue} disabled={!usable || loading.remote} />
    </div>
    {filter !== null && <div className="sf-filter"><input autoFocus type="search" data-testid="sftp-filter" placeholder={t('文件名包含')} value={filter} onChange={e => setFilter(e.target.value)} onKeyDown={e => { if (e.key === 'Escape') setFilter(null) }} /><button data-testid="sftp-filter-close" onClick={() => setFilter(null)} aria-label={t('关闭')}>×</button></div>}
    {log && <><div className="sf-log" data-testid="sftp-log" role="log" ref={logView} style={{ flexBasis: `${logSize}%` }}>
      {messages.map((line, i) => <div key={i} className={line.error ? 'error' : ''}><span>{t(line.error ? '错误' : '状态')}　</span>{line.text}</div>)}
    </div><Divider name="log" min={5} max={32} value={logSize} change={setLogSize} /></>}
    <div className="sf-pair" style={{ gridTemplateColumns: `minmax(0,${split}fr) 6px minmax(0,${100 - split}fr)` }}>
      <SftpPane {...common} pane="local" entries={localEntries} showTree={trees.local} />
      <Divider name="sites" min={18} max={82} value={split} change={setSplit} />
      <SftpPane {...common} pane="remote" entries={remoteEntries} showTree={trees.remote}
        onUploadTransfer={transfer => queue.transfer(captureDrop(transfer))} />
    </div>
    {open && <><Divider name="queue" min={12} max={48} value={queueSize} change={setQueueSize} /><div className="sf-transfers" style={{ flexBasis: `${queueSize}%` }}><TransferPanel queue={queue} /></div></>}
    {find && <FindFiles close={() => setFind(false)} navigate={navigate} />}
  </div>
}
