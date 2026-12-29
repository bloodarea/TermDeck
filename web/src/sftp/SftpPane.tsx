// SFTP 单栏的路径历史、目录树、文件列表和状态栏。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 路径变化必须经 API 确认；拖放只传递浏览器提供的 File 引用。
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { KeyboardEvent, MouseEvent } from 'react'
import { parentPath, useSftpContext, type SftpEntry } from './sftpStore'
import DirectoryTree, { EntryIcon } from './DirectoryTree'
import { beginDrag, endDrag } from './dropModel'
import { contextSelection } from './contextSelection'
import { difference, fileExtension, listRows, ownerGroup, pathChain, selectPaths, summarizeRows, type FileSort, type SortColumn } from './paneModel'
import { errorMessage, request } from '../lib/api'
import { displayLocal, relativeLocal } from './browse'
import { useT } from '../lib/i18n'
import '../styles/sftp.css'
import '../styles/pane.css'

export type { SftpEntry } from './sftpStore'
export type SftpPaneId = 'local' | 'remote'
export type SftpRow = SftpEntry
export type SftpTransferHandler = (side: SftpPaneId, entries: SftpEntry[]) => void | Promise<void>
export type SftpContextMenuHandler = (event: MouseEvent, pane: SftpPaneId, row: SftpEntry | null, entries: SftpEntry[], transfer?: SftpTransferHandler) => void
export interface SftpPaneProps {
  pane: SftpPaneId
  entries?: SftpEntry[]
  onContextMenu?: SftpContextMenuHandler
  onTransfer?: SftpTransferHandler
  showTree?: boolean
  filter?: string
  compare?: boolean
  onNavigate?: (pane: SftpPaneId, path: string) => void
  onSelectionChange?: (pane: SftpPaneId, rows: SftpEntry[]) => void
  onUploadTransfer?: (transfer: DataTransfer) => Promise<void> | void
}
const columns = [
  { key: 'name', label: '文件名', width: 168 }, { key: 'size', label: '文件大小', width: 90 },
  { key: 'type', label: '文件类型', width: 104 }, { key: 'modified', label: '最近修改', width: 142 },
  { key: 'perms', label: '权限', width: 94 }, { key: 'owner', label: '所有者/组', width: 102 },
] as const
const typeLabels = { folder: '文件夹', file: '文件', link: '链接' }
const time = new Intl.DateTimeFormat(undefined, { year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })
const numbers = new Intl.NumberFormat()
function modified(formatted: string) {
  const stamp = Date.parse(formatted)
  return Number.isNaN(stamp) ? formatted : time.format(stamp)
}
const treePercent = (value: number) => Math.min(78, Math.max(10, Math.round(value)))

export default function SftpPane({ pane, entries, showTree = true, compare = false, filter = '', onNavigate, onSelectionChange, onUploadTransfer, onContextMenu, onTransfer }: SftpPaneProps) {
  const t = useT()
  const local = pane === 'local'
  const useSftpStore = useSftpContext()
  const sessionId = useSftpStore(state => state.sessionId)
  const detached = useSftpStore(state => !local && state.detached)
  const path = useSftpStore(state => local ? state.localPath : state.remotePath)
  const storedEntries = useSftpStore(state => local ? state.localEntries : state.remoteEntries)
  const source = entries ?? storedEntries
  const peers = useSftpStore(state => !compare || state.loading.local || state.loading.remote || state.errors.local || state.errors.remote ? null : local ? state.remoteEntries : state.localEntries)
  const peerMap = useMemo(() => peers && new Map(peers.map(entry => [entry.name, entry])), [peers])
  const loading = useSftpStore(state => state.loading[pane])
  const error = useSftpStore(state => state.errors[pane])
  const [root, setRoot] = useState('')
  useEffect(() => {
    if (!local || !sessionId) return
    const controller = new AbortController()
    void request<{ root: string }>('/api/local/upload-plan', { method: 'POST', body: JSON.stringify({ sessionId, path: '' }), signal: controller.signal })
      .then(result => { if (!controller.signal.aborted) setRoot(result.root) })
      .catch(() => { if (!controller.signal.aborted) setRoot('') })
    return () => controller.abort()
  }, [local, sessionId])
  const address = (value: string) => local ? displayLocal(root, value) : value
  const [draft, setDraft] = useState<string | null>(null)
  const [history, setHistory] = useState<string[]>([])
  const [favorites, setFavorites] = useState<string[]>([])
  const [popup, setPopup] = useState(false)
  const [showHidden, setShowHidden] = useState(true)
  const [query, setQuery] = useState('')
  const [searchOpen, setSearchOpen] = useState(false)
  const [treeSize, setTreeSize] = useState(40)
  const [sort, setSort] = useState<FileSort>({ key: 'name', ascending: true })
  const [widths, setWidths] = useState<Partial<Record<SortColumn, number>>>({})
  const resize = useRef<{ x: number; width: number } | null>(null)
  const [selected, setSelected] = useState<Set<string>>(() => new Set())
  const anchor = useRef<string | null>(null)
  const body = useRef<HTMLDivElement>(null)
  const table = useRef<HTMLDivElement>(null)
  const [uploadError, setUploadError] = useState('')
  const [dragging, setDragging] = useState(false)
  const [listed, setListed] = useState(false)
  useEffect(() => {
    if (detached) { setListed(false); setPopup(false); setQuery(''); setSearchOpen(false); setSelected(new Set()) }
    else if (sessionId && !error && !loading) setListed(true)
  }, [sessionId, error, loading, detached])
  const disconnected = !local && (detached || !sessionId || (!!error && !listed && !source.length))
  const rows = useMemo(() => listRows(source, showHidden, [query, filter], sort), [source, showHidden, query, filter, sort])
  const selection = useMemo(() => rows.filter(row => selected.has(row.path)), [rows, selected])
  const summary = useMemo(() => summarizeRows(selection.length ? selection : rows), [selection, rows])
  const selectionCallback = useRef(onSelectionChange)
  useLayoutEffect(() => { selectionCallback.current = onSelectionChange })
  useLayoutEffect(() => { selectionCallback.current?.(pane, selection) }, [pane, selection])
  useLayoutEffect(() => {
    setDraft(null); setPopup(false); setHistory(previous => [path, ...previous.filter(item => item !== path)].slice(0, 20))
    if (table.current) table.current.scrollTop = table.current.scrollLeft = 0
    anchor.current = null; setSelected(new Set())
  }, [pane, path])
  useEffect(() => {
    setSelected(previous => {
      const visible = new Set(rows.map(row => row.path))
      const retained = new Set([...previous].filter(item => visible.has(item)))
      return retained.size === previous.size ? previous : retained
    })
  }, [rows])
  const navigate = (target: string) => {
    setPopup(false); setDraft(null)
    if (onNavigate) onNavigate(pane, target)
    else void useSftpStore.getState().navigate(pane, target)
  }
  const refresh = () => { setPopup(false); void useSftpStore.getState().refresh(pane) }
  const open = (row: SftpEntry) => {
    if (row.type === 'folder') navigate(row.path)
    else useSftpStore.getState().openDialog('edit', pane, row)
  }
  const select = (row: SftpEntry, event: MouseEvent | KeyboardEvent) => {
    const origin = anchor.current
    if (row.name === '..') { setSelected(new Set()); anchor.current = null; return }
    if (!event.shiftKey || !origin) anchor.current = row.path
    setSelected(previous => selectPaths(rows, previous, row.path, origin, event.ctrlKey || event.metaKey, event.shiftKey))
  }
  const openMenu = (event: MouseEvent, row: SftpEntry | null) => {
    if (disconnected) return
    const batch = contextSelection(row, selection)
    if (!row || !selected.has(row.path)) {
      setSelected(new Set(batch.map(entry => entry.path)))
      anchor.current = row?.path ?? null
    }
    onContextMenu?.(event, pane, row, batch, onTransfer)
  }
  const parent: SftpEntry = { name: '..', path: parentPath(path), type: 'folder', size: 0, modified: '', perms: '' }
  const displayRows = disconnected ? [] : [parent, ...rows]
  const columnDefs = columns.slice(0, local ? 4 : columns.length)
  const favorite = favorites.includes(path)
  const crumbs = popup ? pathChain(path) : []
  const status = disconnected ? t('未连接。') : loading ? t('加载中…') : selection.length
    ? t('已选择 {count} 项，共 {bytes} 字节', { count: selection.length, bytes: numbers.format(summary.bytes) })
    : t('{files} 个文件和 {dirs} 个目录。大小总计 {bytes} 字节', { ...summary, bytes: numbers.format(summary.bytes) })
  const siteLabel = t(local ? '本地站点' : '远程站点')
  return <section className="sftp-pane td-fs" data-testid={`sftp-pane-${pane}`} aria-label={t(local ? '本地文件管理器' : '远程文件管理器')} aria-busy={loading}
    onDragOver={event => { if (!local && event.dataTransfer.types.includes('Files')) { event.preventDefault(); event.dataTransfer.dropEffect = disconnected ? 'none' : 'copy'; setDragging(!disconnected) } }}
    onDragLeave={event => { if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDragging(false) }}
    onDrop={event => {
      if (local) return
      event.preventDefault(); setDragging(false)
      if (disconnected) return
      if (!onUploadTransfer) { setUploadError(t('上传入口不可用，请刷新页面')); return }
      setUploadError('')
      void Promise.resolve(onUploadTransfer(event.dataTransfer)).catch(cause => setUploadError(errorMessage(cause)))
    }}
    onKeyDown={event => {
      if (event.key === 'F5') { event.preventDefault(); if (!detached) refresh() }
      if (disconnected) return
      if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'f') { event.preventDefault(); setSearchOpen(true); setPopup(false) }
      if (event.key === 'Escape') { setPopup(false); setSearchOpen(false); setQuery(''); setDraft(path) }
    }}>
    <div className="td-path" data-testid={`sftp-breadcrumb-${pane}`} onBlur={event => { if (!event.currentTarget.contains(event.relatedTarget)) setPopup(false) }}>
      <label>{siteLabel}:<input data-testid={`sftp-path-${pane}`} autoComplete="off" spellCheck={false} value={disconnected ? '' : draft ?? address(path)} disabled={disconnected}
        title={address(path)} onChange={event => setDraft(event.target.value)}
        onKeyDown={event => {
          if (event.key === 'Escape') setDraft(null)
          if (event.key === 'Enter' && !event.nativeEvent.isComposing) { event.preventDefault(); const value = event.currentTarget.value; navigate(local ? relativeLocal(root, value) : value || '/') }
          if (event.key === 'ArrowDown') { event.preventDefault(); setPopup(true) }
        }} /></label>
      <button className="td-path-expand" type="button" aria-label={t('收藏夹')} aria-expanded={popup} disabled={disconnected} data-testid={`sftp-favorites-${pane}`} onClick={() => setPopup(!popup)}>
        <svg viewBox="0 0 12 12" width="12" height="12" aria-hidden="true"><path d="M1 4l5 4 5-4" stroke="currentColor" fill="none" /></svg>
      </button>
      {popup && <div className="td-path-menu" data-testid={`sftp-favorites-popup-${pane}`}>
        <div className="td-path-actions" data-testid={`sftp-toolbar-${pane}`}>
          <button type="button" data-testid={`sftp-favorite-star-${pane}`} aria-pressed={favorite} onClick={() => setFavorites(favorite ? favorites.filter(item => item !== path) : [path, ...favorites])}>{favorite ? `★ ${t('取消收藏当前路径')}` : `☆ ${t('收藏当前路径')}`}</button>
          <button type="button" data-testid={`sftp-refresh-${pane}`} disabled={loading} onClick={refresh}>{t('刷新')}</button>
          <button type="button" data-testid={`sftp-search-${pane}`} onClick={() => { setSearchOpen(true); setPopup(false) }}>{t('搜索文件')}</button>
          <label><input type="checkbox" data-testid={`sftp-hide-files-${pane}`} checked={showHidden} onChange={event => setShowHidden(event.target.checked)} />{t('显示隐藏文件')}</label>
        </div>
        {favorites.map((item, index) => <button type="button" key={`favorite:${item}`} data-testid={`sftp-favorites-open-${pane}-${index}`} onClick={() => navigate(item)}>★ {address(item)}</button>)}
        {crumbs.map((item, index) => <button type="button" key={item} data-testid={`sftp-crumb-${pane}-${index}`} onClick={() => navigate(item)}>{address(item)}</button>)}
        {history.filter(item => !crumbs.includes(item) && !favorites.includes(item)).map((item, index) => <button type="button" key={item} data-testid={`sftp-recent-${pane}-${index}`} onClick={() => navigate(item)}>↶ {address(item)}</button>)}
      </div>}
    </div>
    {searchOpen && <input className="td-find" autoFocus type="search" value={query} data-testid={`sftp-search-input-${pane}`} aria-label={t('按名称搜索文件')} placeholder={t('搜索文件名')} onChange={event => setQuery(event.target.value)} />}
    {!local && dragging && <div className="td-drop" role="status" data-testid="sftp-upload-drop">{t('释放文件，上传到 {path}', { path })}</div>}
    {!local && uploadError && <div className="td-pane-error" role="alert" data-testid="sftp-upload-error">{uploadError}</div>}
    {error && <div className="td-pane-error" data-testid="sftp-error" role="alert">{error} <button type="button" data-testid={`sftp-retry-${pane}`} onClick={refresh}>{t('重试')}</button></div>}
    <div className="td-fs-body" ref={body}>
      {showTree && <>
        <div className="td-tree-scroll" style={{ flexBasis: `${treeSize}%` }}>
          {!disconnected && <DirectoryTree key={sessionId} pane={pane} sessionId={loading || error ? '' : sessionId} path={path} entries={source} showHidden={showHidden} navigate={navigate} />}
        </div>
        <div role="separator" aria-label={t('目录树高度')} aria-orientation="horizontal" aria-valuemin={10} aria-valuemax={78} aria-valuenow={treeSize} tabIndex={0}
          data-testid={`sftp-tree-resize-${pane}`} className="td-tree-resizer" onDoubleClick={() => setTreeSize(40)}
          onPointerDown={event => { if (event.button === 0) event.currentTarget.setPointerCapture(event.pointerId) }}
          onPointerMove={event => {
            if (!event.currentTarget.hasPointerCapture(event.pointerId) || !body.current) return
            const rect = body.current.getBoundingClientRect()
            setTreeSize(treePercent((event.clientY - rect.top) * 100 / rect.height))
          }}
          onKeyDown={event => {
            if (event.key === 'ArrowUp' || event.key === 'ArrowDown') { event.preventDefault(); setTreeSize(treePercent(treeSize + (event.key === 'ArrowUp' ? -5 : 5))) }
          }} />
      </>}
      <div ref={table} className="td-files" tabIndex={0} data-testid={`sftp-list-${pane}`}
        onClick={event => { if (event.target === event.currentTarget) { setSelected(new Set()); anchor.current = null } }}
        onContextMenu={event => { if (event.target === event.currentTarget) openMenu(event, null) }}
        onKeyDown={event => {
          if (disconnected) return
          if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'a') { event.preventDefault(); setSelected(new Set(rows.map(row => row.path))) }
          if (event.key === 'Backspace' && !disconnected) { event.preventDefault(); navigate(parent.path) }
        }}>
        <table className="td-file-table" data-testid={`sftp-table-${pane}`} style={{ width: columnDefs.reduce((total, col) => total + (widths[col.key] ?? col.width), 0) }}>
          <colgroup>{columnDefs.map(col => <col key={col.key} style={{ width: widths[col.key] ?? col.width }} />)}<col /></colgroup>
          <thead><tr>{columnDefs.map(({ key, label, width }) => <th scope="col" key={key} aria-sort={sort.key !== key ? 'none' : sort.ascending ? 'ascending' : 'descending'}>
            <button type="button" data-testid={`sftp-sort-${pane}-${key}`} onClick={() => setSort({ key, ascending: sort.key !== key || !sort.ascending })}>{t(label)}</button>
            <span className="td-col-resize" data-testid={`sftp-column-resize-${pane}-${key}`} onDoubleClick={() => setWidths(previous => ({ ...previous, [key]: width }))}
              onPointerDown={event => {
                if (event.button !== 0) return
                resize.current = { x: event.clientX, width: widths[key] ?? width }; event.currentTarget.setPointerCapture(event.pointerId)
              }} onPointerMove={event => {
                if (!resize.current || !event.currentTarget.hasPointerCapture(event.pointerId)) return
                const size = Math.max(48, resize.current.width + event.clientX - resize.current.x)
                setWidths(previous => ({ ...previous, [key]: size }))
              }} />
          </th>)}<th aria-hidden="true" /></tr></thead>
          <tbody>{displayRows.map((row, index) => {
            const picked = index > 0 && selected.has(row.path)
            const diff = index > 0 && peerMap ? difference(row, peerMap) : ''
            const hint = diff === 'missing' ? t('仅此侧存在') : diff ? t('大小或类型不同') : ''
            return <tr key={row.name} data-testid={`sftp-row-${pane}-${index}`} aria-selected={picked} data-diff={diff} tabIndex={0}
              draggable={index > 0 && !!sessionId && !loading && !disconnected}
              onDragStart={event => {
                if (!index || !sessionId || disconnected || loading) { event.preventDefault(); return }
                if (!picked) { setSelected(new Set([row.path])); anchor.current = row.path }
                beginDrag(event.dataTransfer, sessionId, pane, contextSelection(row, selection).map(entry => entry.path))
              }} onDragEnd={endDrag}
              onClick={event => select(row, event)} onDoubleClick={() => open(row)}
              onKeyDown={event => {
                if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); select(row, event); if (event.key === 'Enter') open(row) }
                if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
                  event.preventDefault()
                  const offset = event.key === 'ArrowDown' ? 1 : -1
                  const next = displayRows[index + offset]
                  if (next) {
                    const sibling = offset > 0 ? event.currentTarget.nextElementSibling : event.currentTarget.previousElementSibling
                    if (sibling instanceof HTMLElement) sibling.focus()
                    if (!event.ctrlKey && !event.metaKey) select(next, event)
                  }
                }
              }}
              onContextMenu={event => openMenu(event, index ? row : null)}>
              <td title={hint ? `${row.name} · ${hint}` : row.name}><span className="td-entry-name"><EntryIcon type={row.type} /><span>{row.name}</span></span></td>
              <td title={row.type === 'file' ? `${row.size} B` : ''}>{row.type === 'file' && numbers.format(row.size)}</td>
              <td>{index > 0 && [fileExtension(row), t(typeLabels[row.type])].filter(Boolean).join(' ')}</td>
              <td title={row.modified}>{modified(row.modified)}</td>
              {!local && <><td title={row.perms}>{row.perms}</td><td title={ownerGroup(row)}>{ownerGroup(row)}</td></>}
              <td />
            </tr>
          })}</tbody>
        </table>
        {!loading && (disconnected || (!error && !rows.length)) && <div className="td-files-empty" role="status" data-testid={`sftp-empty-${pane}`}
          onContextMenu={event => openMenu(event, null)}>{disconnected ? <span data-testid="sftp-offline">{t('没有连接到任何服务器')}</span> : t(query || filter ? '无匹配文件' : '暂无文件')}</div>}
      </div>
    </div>
    <div className="td-file-status" role="status" aria-live="polite" title={status} data-testid={`sftp-status-${pane}`}>{status}</div>
  </section>
}
