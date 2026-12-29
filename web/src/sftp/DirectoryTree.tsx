// SFTP 目录树，按需读取展开节点，不改变文件列表的当前位置。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 当前目录复用列表数据，异步响应只能更新对应路径对应会话的分支。
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { errorMessage } from '../lib/api'
import { useT } from '../lib/i18n'
import { sftpApi, type SftpSide } from '../lib/sftp'
import type { SftpEntry } from './sftpStore'
import { byName, pathChain } from './paneModel'
import { beginDrag, endDrag } from './dropModel'

export function EntryIcon({ type }: { type: SftpEntry['type'] }) {
  return <svg className="td-entry-icon" viewBox="0 0 16 16" aria-hidden="true">
    {type === 'folder' ? <>
      <path fill="#e8a330" d="M0 3q0-1 1-1h4l2 2h7q1 0 1 1v8H0z" />
      <path fill="#fff1b7" d="M1 5h13v2H1z" />
      <path fill="#ffcb50" stroke="#dfa022" strokeWidth=".6" d="M.5 13.5 2 6h13.6l-1.5 7.5z" />
      <path fill="#ffb733" d="m1 13 .4-2h12.9l-.5 2z" />
    </> : type === 'link' ? <path fill="none" stroke="currentColor" strokeWidth="1.5" d="m7 5 2-2a3 3 0 0 1 4 4l-2 2M5 7 3 9a3 3 0 0 0 4 4l2-2M5 11l6-6" />
      : <path fill="var(--sftp-path-bg)" stroke="currentColor" d="M2.5 1.5h7l4 4v9h-11zM9.5 2v4h4M5 9h6m-6 2h5" />}
  </svg>
}

// 展开/折叠图标：原来用等宽字体画 + / −，字形随平台与字号变、笔画不匀且偏小。
// 这里整枚用矢量重绘：圆角描边方框标出可点范围，内部加减号为圆头笔画，几何固定不随字体漂移。
function ToggleIcon({ expanded }: { expanded: boolean }) {
  return <svg className="td-tree-toggle-icon" viewBox="0 0 14 14" aria-hidden="true" focusable="false">
    <rect className="td-tree-toggle-frame" x="1" y="1" width="12" height="12" rx="2.75" />
    <path className="td-tree-toggle-glyph" d="M4.4 7h5.2" />
    {!expanded && <path className="td-tree-toggle-glyph" d="M7 4.4v5.2" />}
  </svg>
}

type Folder = Pick<SftpEntry, 'name' | 'path'>
interface TreeProps {
  pane: SftpSide
  sessionId: string
  path: string
  entries: SftpEntry[]
  showHidden: boolean
  navigate: (path: string) => void
}
interface BranchProps extends TreeProps {
  chain: string[]
  folder: Folder
  depth: number
}
function Branch(props: BranchProps) {
  const t = useT()
  const { pane, sessionId, path, entries, folder, chain, depth, showHidden, navigate } = props
  const current = path === folder.path
  const ancestor = chain[depth] === folder.path
  const [expanded, setExpanded] = useState(ancestor)
  const [children, setChildren] = useState<Folder[]>()
  const [failure, setFailure] = useState('')
  const [loading, setLoading] = useState(false)
  const label = useRef<HTMLButtonElement>(null)
  useLayoutEffect(() => {
    if (ancestor) setExpanded(true)
    if (current) label.current?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  }, [ancestor, current, path])
  const fromList = useMemo(() => current ? entries.filter(entry => entry.type === 'folder').sort(byName) : undefined, [current, entries])
  useEffect(() => {
    if (fromList) {
      setChildren(fromList.map(({ name, path }) => ({ name, path })))
      setLoading(false); setFailure('')
      return
    }
    if (!sessionId) { setLoading(false); return }
    if (!expanded || children) return
    let cancelled = false
    setLoading(true); setFailure('')
    sftpApi.list(pane, sessionId, folder.path).then(result => {
      if (cancelled) return
      setLoading(false)
      setChildren((result.entries ?? []).filter(entry => entry.isDir).map(({ name, path }) => ({ name, path }))
        .sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true })))
    }).catch(cause => {
      if (!cancelled) { setLoading(false); setFailure(errorMessage(cause)) }
    })
    return () => { cancelled = true }
  }, [pane, sessionId, folder.path, expanded, fromList, !!children])
  const visible = (fromList ?? children ?? []).filter(entry => entry.name !== '.' && entry.name !== '..' &&
    (showHidden || !entry.name.startsWith('.') || chain[depth + 1] === entry.path) && entry.path !== folder.path)
  // 直接输入深层路径时，即使祖先无列目录权限，也能沿已确认的路径返回。
  const next = ancestor && chain[depth + 1]
  if (next && !visible.some(entry => entry.path === next)) visible.push({ name: next.split('/').pop()!, path: next })
  const canExpand = !(fromList || children) || visible.length > 0
  const id = `${pane}-${encodeURIComponent(folder.path)}`
  const toggle = () => {
    if (expanded && !current) setChildren(undefined)
    setExpanded(value => !value)
  }
  return <li role="treeitem" aria-expanded={canExpand ? expanded : undefined} aria-selected={current}>
    <div className="td-tree-line">
      {canExpand ? <button type="button" className="td-tree-toggle" data-testid={`sftp-tree-toggle-${id}`} aria-expanded={expanded}
        aria-label={`${t(expanded ? '折叠' : '展开')} ${folder.name}`} onClick={toggle}><ToggleIcon expanded={expanded} /></button> : <span className="td-tree-leaf" />}
      <button ref={label} type="button" className="td-tree-name" data-testid={`sftp-tree-folder-${id}`} title={folder.path}
        draggable={!!sessionId && depth > 0} onDragEnd={endDrag}
        onDragStart={event => {
          if (!sessionId || !depth) { event.preventDefault(); return }
          beginDrag(event.dataTransfer, sessionId, pane, [folder.path])
        }}
        aria-current={current ? 'location' : undefined} onClick={() => navigate(folder.path)}>
        <EntryIcon type="folder" />{folder.name}
      </button>
      {expanded && loading && <span role="status">{t('加载中…')}</span>}
    </div>
    {expanded && failure && <div className="td-tree-error" role="alert">{failure}</div>}
    {expanded && visible.length > 0 && <ul role="group">{visible.map(entry => <Branch {...props} key={entry.path} folder={entry} depth={depth + 1} />)}</ul>}
  </li>
}

export default function DirectoryTree(props: TreeProps) {
  const t = useT()
  const chain = pathChain(props.path)
  const name = props.pane === 'local' ? t('本地站点') : '/'
  return <ul className="td-tree" role="tree" aria-label={t(props.pane === 'local' ? '本地目录树' : '远程目录树')} data-testid={`sftp-tree-${props.pane}`}>
    <Branch {...props} depth={0} folder={{ name, path: chain[0] }} chain={chain} />
  </ul>
}
