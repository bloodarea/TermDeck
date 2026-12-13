// SFTP 单栏：服务端目录、工具栏、面包屑与右键事件接入点。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 所有路径都是服务端根内路径；目录变化必须经 API 确认。
import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { MouseEvent } from 'react'
import { joinPath, parentPath, useSftpContext } from './sftpStore'
import type { SftpEntry } from './sftpStore'
import '../styles/sftp.css'
import { api, errorMessage } from '../lib/api'
import { useT } from '../lib/i18n'
export type { SftpEntry } from './sftpStore'
export type SftpPaneId = 'local' | 'remote'
export type SftpRow = SftpEntry
export type SftpContextMenuHandler = (event: MouseEvent, pane: SftpPaneId, row: SftpEntry | null) => void
export interface SftpPaneProps { pane: SftpPaneId; entries?: SftpEntry[]; onContextMenu?: SftpContextMenuHandler }
const columns = [
  { key: 'name', label: '名称' }, { key: 'size', label: '大小' },
  { key: 'type', label: '类型' }, { key: 'modified', label: '修改时间' }, { key: 'perms', label: '权限' },
] as const
const typeLabels = { folder: '文件夹', file: '文件', link: '链接' }
type SortKey = typeof columns[number]['key']
function EntryIcon({ type }: { type: SftpEntry['type'] }) {
  return <svg className={`sftp-entry-icon sftp-entry-icon-${type}`} viewBox="0 0 20 20" aria-hidden="true">
    {type === 'folder' ? <path fill="currentColor" d="M1 5h7l2-2h7v3h2l-2 11H1V5zm10 0-2 2h6V5h-4z" />
      : type === 'link' ? <g fill="none" stroke="currentColor" strokeWidth="1.5"><path d="m8 7-2-2a3 3 0 0 0-4 4l4 4a3 3 0 0 0 4 0m2 0 2 2a3 3 0 0 0 4-4l-4-4a3 3 0 0 0-4 0M6 8l8 4" /></g>
        : <path fill="none" stroke="currentColor" d="M4 2h8l4 4v12H4zM12 2v5h4" />}
  </svg>
}
export default function SftpPane(props: SftpPaneProps) {
  const t = useT()
  const fileInput = useRef<HTMLInputElement>(null)
  const uploading = useRef(false)
  const [uploadBusy, setUploadBusy] = useState(false)
  const [uploadError, setUploadError] = useState('')
  const [dragging, setDragging] = useState(false)
  const useSftpStore = useSftpContext()
  const uploadFiles = async (files: File[]) => {
    if (!files.length || uploading.current) return
    const state = useSftpStore.getState(), sessionId = state.sessionId, directory = state.remotePath
    if (!sessionId) { setUploadError(t("请先选择 SSH 会话")); return }
    uploading.current = true; setUploadBusy(true); setUploadError('')
    useSftpStore.setState({ transferPanelOpen: true })
    const failures: string[] = []
    for (const file of files) {
      try {
        if (/[\\/]/.test(file.name) || file.name === '.' || file.name === '..') throw new Error(t("文件名称不能包含路径分隔符"))
        const remotePath = joinPath(directory, file.name)
        const result = await api.transfers.upload(sessionId, remotePath, file)
        // REST registration reconciles missed early WS events; never invent completion/progress.
        if (useSftpStore.getState().sessionId === sessionId) {
          await useSftpStore.getState().refreshTransfers()
          if (!useSftpStore.getState().transfers.some(task => task.transferId === result.transferId)) {
            failures.push(t("{name}：已接受上传，但传输记录暂不可见，请刷新任务", { name: file.name }))
          }
          await useSftpStore.getState().refresh('remote')
        }
      } catch (cause) { failures.push(`${file.name}：${errorMessage(cause)}`) }
    }
    if (useSftpStore.getState().sessionId === sessionId) setUploadError(failures.join('；'))
    uploading.current = false; setUploadBusy(false)
  }
  const { pane, entries, onContextMenu } = props
  const local = pane === 'local'
  const path = useSftpStore((state) => local ? state.localPath : state.remotePath)
  const storedEntries = useSftpStore((state) => local ? state.localEntries : state.remoteEntries)
  const loading = useSftpStore((state) => state.loading[pane])
  const error = useSftpStore((state) => state.errors[pane])
  const tableContainer = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => { if (tableContainer.current) tableContainer.current.scrollLeft = 0 }, [pane, path])
  const [showHidden, setShowHidden] = useState(true)
  const [favorite, setFavorite] = useState(false)
  const [favoritesOpen, setFavoritesOpen] = useState(false)
  const [searchOpen, setSearchOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [selected, setSelected] = useState<string | null>(null)
  const [activeCrumb, setActiveCrumb] = useState<number | null>(null)
  const [refreshCount, setRefreshCount] = useState(0)
  const [sort, setSort] = useState<{ key: SortKey; direction: 'asc' | 'desc' } | null>(null)
  const crumbs = [local ? t("本地") : '/', ...path.split('/').filter((part) => part && part !== '.')]
  const parentEntry: SftpEntry = { name: '..', path: parentPath(path), type: 'folder', size: 0, modified: '', perms: '' }
  const rows = useMemo(() => {
    const source = entries ?? storedEntries
    const filtered = source.filter((row) => row.name !== '..' && (showHidden || !row.name.startsWith('.')) && row.name.toLocaleLowerCase().includes(query.toLocaleLowerCase()))
    if (sort) filtered.sort((a, b) => {
      const result = sort.key === 'size' ? a.size - b.size : a[sort.key].localeCompare(b[sort.key], 'zh-CN', { numeric: true })
      return sort.direction === 'asc' ? result : -result
    })
    return [parentEntry, ...filtered]
  }, [entries, storedEntries, path, query, showHidden, sort])
  const open = (row: SftpEntry) => {
    if (row.type === 'folder') void useSftpStore.getState().navigate(pane, row.path)
    else useSftpStore.getState().openDialog('edit', pane, row)
  }
  function toggleSort(key: SortKey) { setSort((previous) => ({ key, direction: previous?.key === key && previous.direction === 'asc' ? 'desc' : 'asc' })) }
  return <section className="sftp-pane" data-testid={`sftp-pane-${pane}`} aria-label={t(local ? '本地文件管理器' : '远程文件管理器')} aria-busy={loading || uploadBusy}
    onDragOver={event => { if (!local && event.dataTransfer.types.includes('Files')) { event.preventDefault(); event.dataTransfer.dropEffect = 'copy'; setDragging(true) } }}
    onDragLeave={event => { if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDragging(false) }}
    onDrop={event => { if (local) return; event.preventDefault(); setDragging(false); void uploadFiles(Array.from(event.dataTransfer.files)) }}>
    <div className="sftp-toolbar" data-testid={`sftp-toolbar-${pane}`}>
      <span className="sftp-pane-title">{local ? t("本地") : t("远程")}</span>
      {!local && <><button type="button" data-testid="sftp-upload-browser" disabled={uploadBusy} onClick={() => fileInput.current?.click()}>{uploadBusy ? t("上传中…") : t("上传文件")}</button>
        <input ref={fileInput} type="file" multiple hidden data-testid="sftp-upload-input" disabled={uploadBusy} onChange={event => { const files = Array.from(event.currentTarget.files ?? []); event.currentTarget.value = ''; void uploadFiles(files) }} /></>}
      <label className="sftp-hidden-files"><input type="checkbox" data-testid={`sftp-hide-files-${pane}`} checked={showHidden} aria-label={t("显示隐藏文件")} onChange={(event) => setShowHidden(event.target.checked)} />{t("隐藏文件")}</label>
      <span className="sftp-help" title={t("隐藏文件通常以点号开头；勾选后显示这些文件。")} aria-label={t("隐藏文件说明")}>ⓘ</span>
      <button type="button" data-testid={`sftp-refresh-${pane}`} title={t("刷新目录")} disabled={loading} onClick={() => { setRefreshCount((count) => count + 1); setSelected(null); void useSftpStore.getState().refresh(pane) }}>{t("刷新")}</button>
      <button type="button" data-testid={`sftp-favorites-${pane}`} aria-expanded={favoritesOpen} onClick={() => setFavoritesOpen((value) => !value)}>{t("收藏夹")}</button>
      <button type="button" className="sftp-search" data-testid={`sftp-search-${pane}`} aria-label={t("搜索文件")} aria-expanded={searchOpen} onClick={() => { setSearchOpen((value) => !value); setQuery('') }}><svg viewBox="0 0 20 20" aria-hidden="true"><circle cx="8" cy="8" r="5" /><path d="m12 12 5 5" /></svg></button>
    </div>
    {favoritesOpen && <div className="sftp-favorites-popup" data-testid={`sftp-favorites-popup-${pane}`}>
      {favorite ? <button type="button" data-testid={`sftp-favorites-open-${pane}`} onClick={() => { void useSftpStore.getState().navigate(pane, path); setFavoritesOpen(false) }}>{local ? t("本地") : ''}{path}</button> : <span>{t("暂无收藏，点击路径右侧星标添加")}</span>}
    </div>}
    <div className="sftp-breadcrumb" data-testid={`sftp-breadcrumb-${pane}`}>
      <svg className="sftp-path-icon" viewBox="0 0 20 20" aria-hidden="true">{local ? <path d="M2 3h16v11H2zM10 14v4m-4 0h8" /> : <path d="M5 15a4 4 0 0 1-1-8 6 6 0 0 1 11-1 4.5 4.5 0 0 1 0 9H5z" />}</svg>
      <div className="sftp-crumbs">{crumbs.map((crumb, index) => <span className="sftp-crumb" key={`${index}-${crumb}`}>
        <button type="button" data-testid={`sftp-crumb-${pane}-${index}`} aria-pressed={activeCrumb === index} className={activeCrumb === index ? 'is-active' : ''} onClick={() => { setActiveCrumb(index); void useSftpStore.getState().navigate(pane, index ? joinPath(local ? '.' : '/', crumbs.slice(1, index + 1).join('/')) : local ? '.' : '/') }}>{crumb}</button>
        <span className="sftp-crumb-separator" aria-hidden="true">▶</span>
      </span>)}</div>
      <button type="button" className="sftp-favorite-star" data-testid={`sftp-favorite-star-${pane}`} aria-label={favorite ? t("取消收藏当前路径") : t("收藏当前路径")} aria-pressed={favorite} onClick={() => setFavorite((value) => !value)}>{favorite ? '★' : '☆'}</button>
    </div>
    {searchOpen && <input className="sftp-search-input" autoFocus type="search" value={query} data-testid={`sftp-search-input-${pane}`} aria-label={t("按名称搜索文件")} placeholder={t("搜索文件名")} onChange={(event) => setQuery(event.target.value)} />}
    {!local && dragging && <p role="status" data-testid="sftp-upload-drop">{t("释放文件，上传到 {path}（单文件 ≤64MB）", { path })}</p>}
    {!local && uploadError && <p role="alert" data-testid="sftp-upload-error">{uploadError}</p>}
    {error && <p data-testid="sftp-error" role="alert">{local ? t("本地") : t("远程")}：{error}</p>}
    <span className="sftp-sr-only" role="status" aria-live="polite">{loading ? t("加载中，") : ''}{refreshCount ? t("已刷新 {count} 次，", { count: refreshCount }) : ''}{t("{count} 个项目", { count: rows.length - 1 })}</span>
    <div ref={tableContainer} className="sftp-table-container" onContextMenu={(event) => { if (event.target === event.currentTarget) onContextMenu?.(event, pane, null) }}>
      <table className="sftp-table" data-testid={`sftp-table-${pane}`}><colgroup>{columns.map(({ key }) => <col key={key} />)}</colgroup>
        <thead><tr>{columns.map(({ key, label }) => <th key={key} scope="col" aria-sort={sort?.key === key ? sort.direction === 'asc' ? 'ascending' : 'descending' : 'none'}>
          <button type="button" data-testid={`sftp-sort-${pane}-${key}`} onClick={() => toggleSort(key)}>{t(label)}<span className="sftp-sort-arrows" aria-hidden="true"><span className={sort?.key === key && sort.direction === 'asc' ? 'is-active' : ''}>▲</span><span className={sort?.key === key && sort.direction === 'desc' ? 'is-active' : ''}>▼</span></span></button>
        </th>)}</tr></thead>
        <tbody>{rows.map((row, index) => <tr key={row.name} data-testid={`sftp-row-${pane}-${index}`} aria-selected={selected === row.name} className={selected === row.name ? 'is-selected' : ''} tabIndex={0} onClick={() => setSelected(row.name)} onDoubleClick={() => open(row)}
          onKeyDown={(event) => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); setSelected(row.name); if (event.key === 'Enter') open(row) } }}
          onContextMenu={(event) => { setSelected(row.name); props.onContextMenu?.(event, pane, row) }}>
          <td title={row.name}><span className="sftp-entry-name"><EntryIcon type={row.type} /><span>{row.name}</span></span></td>
          <td>{row.type === 'file' ? `${row.size} B` : ''}</td><td>{row.name === '..' ? '' : t(typeLabels[row.type])}</td><td title={row.modified}>{row.modified}</td><td>{row.perms}</td>
        </tr>)}</tbody>
      </table>
      {!loading && !error && rows.length === 1 && <p role="status" data-testid={`sftp-empty-${pane}`}>{t(query ? "无匹配文件" : "暂无文件")}</p>}
    </div>
  </section>
}
