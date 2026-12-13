// 会话侧栏：共享会话列表、服务端搜索、排序与菜单操作。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：列表只读写 useWorkspace；所有写操作以后端响应为准，删除须确认。
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { MouseEvent } from 'react'
import { api, errorMessage, type SessionSummary } from '../lib/api'
import { useWorkspace } from '../sessions/store'
import { IconCaretRight, IconDesktop, IconMore, IconPlus, IconSearch, IconSync, IconVerticalAlignMiddle } from '../icons'
import SessionTree from './SessionTree'
import SessionContextMenu, { SessionLogPanel } from './SessionContextMenu'
import GroupMenu from './GroupMenu'
import SessionModal from './SessionModal'
import SidebarBlankMenu, { type BlankMenuAction } from './SidebarBlankMenu'
import { useModalOrigin } from '../lib/modalOrigin'
import { tdToast } from '../lib/toast'
import ChildWindowModal from './ChildWindowModal'
import '../styles/sidebar.css'
import { AdvancedPanelFrame } from '../panels/PortForwardPanel'
import { useT } from '../lib/i18n'
import '../panels/completion.css'

export default function SessionSidebar() {
  const t = useT()
  const [groupAction, setGroupAction] = useState<{ kind: 'rename' | 'delete'; name: string } | null>(null)
  const [groupValue, setGroupValue] = useState('')
  const [groupError, setGroupError] = useState('')
  const [serverGroups, setServerGroups] = useState<{ name: string; count: number }[]>([])
  const [groupBusy, setGroupBusy] = useState(false)
  const groupOperation = useRef(false)
  // 目标分组候选（替代浏览器原生 datalist：原生下拉箭头在自有深色 UI 里像个异物）。
  const groupSuggestions = useMemo(() => {
    if (!groupAction) return []
    return [...new Set(['默认', ...serverGroups.map(group => group.name)])]
      .filter(name => name !== groupAction.name)
      .slice(0, 6)
  }, [groupAction, serverGroups])
  // 分组标题的「⋯」下拉：记录分组与触发按钮的视口坐标（菜单由 portal 定位）。
  const [groupMenu, setGroupMenu] = useState<{ group: string; x: number; y: number } | null>(null)
  // 「＋ 在分组内新建会话」：把分组名预填进新建弹窗。
  const [creatingGroup, setCreatingGroup] = useState<string | null>(null)
  const startGroupAction = (kind: 'rename' | 'delete', name: string) => {
    setGroupAction({ kind, name }); setGroupValue(kind === 'rename' ? name : '默认'); setGroupError(''); setServerGroups([])
    void api.groups.list().then(result => setServerGroups(result.groups)).catch(error => setGroupError(errorMessage(error)))
  }
  const changeGroup = async () => {
    if (!groupAction || groupOperation.current) return
    const value = groupValue.trim()
    if (!value || value === groupAction.name) { setGroupError('请输入与原分组不同的目标分组'); return }
    groupOperation.current = true; setGroupBusy(true); setGroupError('')
    try {
      if (groupAction.kind === 'rename') await api.groups.rename(groupAction.name, value)
      else await api.groups.remove(groupAction.name, value)
      await useWorkspace.getState().refreshSessions(); setGroupAction(null)
    } catch (error) { setGroupError(errorMessage(error)) }
    finally { groupOperation.current = false; setGroupBusy(false) }
  }
  // 分组标题右侧的悬浮操作：＋ 直接在该分组内新建会话；⋯ 打开下拉（重命名 / 删除分组）。
  const newSessionLabel = (group: string) => t('在「{group}」新建会话', { group })
  const renderGroupActions = (group: string) => <div className="group-hover-actions" role="group" aria-label={t('{group} 分组操作', { group })} onContextMenu={event => event.stopPropagation()}>
    {/* 顺序照参考布局：⋯ 在前，＋ 在最后（最右）。 */}
    <button type="button" className="group-action" data-testid={`group-menu-${group}`} aria-label={t('{group} 分组操作', { group })}
      title={t('{group} 分组操作', { group })} aria-haspopup="menu" aria-expanded={groupMenu?.group === group}
      onClick={(event) => {
        if (groupMenu?.group === group) { setGroupMenu(null); return }
        const box = event.currentTarget.getBoundingClientRect()
        // 菜单左边对齐触发按钮左边（右边只用来夹进视口，不作为对齐基准）。
        setGroupMenu({ group, x: box.left, y: box.bottom + 4 })
      }}>
      <IconMore size={14} />
    </button>
    <button type="button" className="group-action" data-testid={`group-new-${group}`} aria-label={newSessionLabel(group)} title={newSessionLabel(group)}
      onClick={() => setCreatingGroup(group)}>
      <IconPlus size={14} />
    </button>
  </div>
  const sessions = useWorkspace((state) => state.sessions)
  const sessionsLoading = useWorkspace((state) => state.sessionsLoading)
  const sessionsError = useWorkspace((state) => state.sessionsError)
  const refreshSessions = useWorkspace((state) => state.refreshSessions)
  const [editing, setEditing] = useState<{ sessionId: string; name: string }>()
  const iconColors = useMemo(() => Object.fromEntries(sessions.map((session) => [session.id, session.color || 'var(--text-secondary)'])), [sessions])
  const reconnectStatuses: Record<string, string> = {}
  const [logSession, setLogSession] = useState<SessionSummary | null>(null)
  const closeLog = useCallback(() => setLogSession(null), [])
  const openTab = useWorkspace((state) => state.openTab)
  const tabs = useWorkspace((state) => state.tabs)
  const activeTabId = useWorkspace((state) => state.activeTabId)
  const activeSessionId = tabs.find((tab) => tab.id === activeTabId)?.sessionId
  const [query, setQuery] = useState(() => useWorkspace.getState().sessionQuery)
  useEffect(() => {
    if (query === useWorkspace.getState().sessionQuery) return
    const timer = window.setTimeout(() => { void refreshSessions(query).catch(() => {}) }, 250)
    return () => window.clearTimeout(timer)
  }, [query, refreshSessions])
  const selectionMode = useWorkspace((state) => state.selectionMode)
  const selectedSessionIds = useWorkspace((state) => state.selectedSessionIds)
  const setSelectionMode = useWorkspace((state) => state.setSelectionMode)
  const setSelectedSessionIds = useWorkspace((state) => state.setSelectedSessionIds)
  const collapsedGroups = useWorkspace((state) => state.collapsedGroups)
  const setCollapsedGroups = useWorkspace((state) => state.setCollapsedGroups)
  const collapsed = useMemo(() => new Set(collapsedGroups), [collapsedGroups])
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [syncing, setSyncing] = useState(false)
  // 编辑弹窗：按 sessionType 分流
  const [editingSession, setEditingSession] = useState<SessionSummary | null>(null)
  // 「子窗口打开」：应用内模态框（不是浏览器新窗口）
  const [childWindowSession, setChildWindowSession] = useState<SessionSummary | null>(null)
  // 侧栏空白处右键菜单
  const [blankMenu, setBlankMenu] = useState<{ x: number; y: number } | null>(null)
  // 模态框从「右键菜单所在位置」展开/收回
  const { origin, capture } = useModalOrigin()
  const [context, setContext] = useState<{ sessionId: string; x: number; y: number } | null>(null)
  const closeMenu = useCallback(() => setContext(null), [])
  const visibleSessions = sessions
  const groups = useMemo(() => [...new Set(sessions.map((session) => session.group || '默认'))], [sessions])
  const allCollapsed = groups.length > 0 && groups.every((group) => collapsed.has(group))
  const selected = useMemo(() => new Set(selectedSessionIds.filter((id) => sessions.some((session) => session.id === id))), [selectedSessionIds, sessions])
  const visibleGroups = useMemo(() => {
    const result = new Map<string, SessionSummary[]>()
    for (const session of visibleSessions) {
      const group = session.group || '默认'
      result.set(group, [...(result.get(group) ?? []), session])
    }
    return [...result]
  }, [visibleSessions])
  const toggleGroup = (group: string) => setCollapsedGroups(collapsed.has(group) ? collapsedGroups.filter((item) => item !== group) : [...collapsedGroups, group])
  const finishSelection = () => { setSelectionMode(false); setConfirmDelete(false) }
  const toggleSelection = (id: string) => {
    setSelectedSessionIds(selected.has(id) ? [...selected].filter((item) => item !== id) : [...selected, id])
    setConfirmDelete(false)
  }
  const [mutating, setMutating] = useState(false)
  const deleteSelected = async () => {
    if (!selected.size || mutating) return
    setMutating(true)
    try {
      const results = await Promise.allSettled([...selected].map((id) => api.sessions.remove(id)))
      await refreshSessions()
      const failed = results.filter((result) => result.status === 'rejected')
      if (failed.length) notify('error', '删除会话', t('{count} 个删除失败，请刷新后重试', { count: failed.length }), 4000)
      else {
        const session = sessions.find((item) => selected.has(item.id))
        finishSelection()
        if (session && selected.size === 1) notify('success', '删除会话', t('删除会话{name}成功', { name: session.name }), 2000)
        else notify('success', '删除会话', t('所选会话已删除'))
      }
    } catch (error) { notify('error', '删除会话', errorMessage(error), 4000) }
    finally { setMutating(false) }
  }
  const syncSessions = async () => {
    if (syncing) return
    setSyncing(true)
    try {
      await refreshSessions()
      notify('success', '刷新会话', t('已同步 {count} 个会话', { count: useWorkspace.getState().sessions.length }))
    } catch (error) { notify('error', '刷新会话', errorMessage(error), 4000) }
    finally { setSyncing(false) }
  }
  const reorder = async (sourceId: string, targetId: string) => {
    // 搜索结果可能是不完整分组，排序前从服务端读取完整组。
    const source = sessions.find((session) => session.id === sourceId)
    const target = sessions.find((session) => session.id === targetId)
    if (!source || !target || sourceId === targetId || source.group !== target.group || mutating) return
    setMutating(true)
    try {
      const { sessions: groupSessions } = await api.sessions.list({ group: source.group })
      const ids = groupSessions.map((session) => session.id)
      const from = ids.indexOf(sourceId)
      const to = ids.indexOf(targetId)
      if (from < 0 || to < 0) throw new Error('会话已变更，请刷新后重试')
      ids.splice(from, 1)
      ids.splice(to, 0, sourceId)
      await api.sessions.reorder(source.group, ids)
      await refreshSessions()
      notify('success', '会话排序', t('排序已保存'))
    } catch (error) { notify('error', '会话排序', errorMessage(error), 4000) }
    finally { setMutating(false) }
  }
  const showMenu = (event: MouseEvent<HTMLButtonElement>, session: SessionSummary) => {
    event.preventDefault()
    // 必须阻止冒泡：根元素挂了空白处菜单，否则两个菜单会同时弹出
    event.stopPropagation()
    setBlankMenu(null)
    setContext({ sessionId: session.id, x: event.clientX, y: event.clientY })
  }
  const mutate = async (label: string, action: () => Promise<unknown>) => {
    if (mutating) return
    setMutating(true)
    try { await action(); await refreshSessions(); notify('success', label, t('操作成功')) }
    catch (error) { notify('error', label, errorMessage(error), 4000) }
    finally { setMutating(false) }
  }
  const copySession = (session: SessionSummary) => { void mutate('克隆会话', () => api.sessions.clone(session.id)) }
  const confirmRename = async () => {
    const name = editing?.name.trim()
    if (!editing || !name || mutating) return
    const id = editing.sessionId
    await mutate('重命名', async () => { await api.sessions.patch(id, { name }); setEditing(undefined) })
  }
  const deleteSession = (session: SessionSummary) => {
    setSelectionMode(true)
    setSelectedSessionIds([session.id])
    setConfirmDelete(true)
  }
  const changeIcon = (session: SessionSummary, color: string) => {
    const colors: Record<string, string> = { none: '', yellow: '#fadb14', blue: '#1890ff', green: '#52c41a', orange: '#fa8c16', purple: '#722ed1', red: '#f5222d' }
    void mutate('修改颜色', () => api.sessions.patch(session.id, { color: colors[color] ?? '' }))
  }
  // 通知：统一走右上角 sonner（见 lib/toast.tsx）；title 是动作名，description 是结果细节。
  const notify = (type: 'success' | 'error' | 'info', message: string, description: string, duration = 1500) => {
    tdToast[type](<span data-testid="session-notice">{t(message)}</span>, { id: 'session-notice', description, duration })
  }
  // 编辑：按 sessionType 打开对应编辑弹窗（ssh / telnet / serial 分流）
  const editSession = (session: SessionSummary) => {
    // 菜单项的点击坐标即展开原点
    capture({ clientX: context?.x ?? 0, clientY: context?.y ?? 0 })
    setEditingSession(session)
  }
  // 导出内容必须由服务端脱敏并记录审计。
  const exportSession = (session: SessionSummary) => { void exportSessions(session) }
  const exportSessions = async (session?: SessionSummary) => {
    try {
      const payload = await api.sessions.exportAll(session ? [session.id] : undefined)
      const blob = new Blob([JSON.stringify(payload, null, 2)], { type: 'application/json' })
      const url = URL.createObjectURL(blob)
      const link = document.createElement('a')
      link.href = url
      link.download = session ? `${session.name}.termdeck.json` : 'termdeck-sessions.termdeck.json'
      link.click()
      URL.revokeObjectURL(url)
      notify('success', '导出会话', t('已导出 {count} 个会话', { count: payload.sessions.length }), 2000)
    } catch (error) {
      notify('error', '导出会话', t('导出会话失败, 请重试：{error}', { error: errorMessage(error) }), 4000)
    }
  }
  // 子窗口打开：不走 IPC 新开子窗口，统一在应用内打开
  // 「子窗口打开」：在应用内用模态框展示该会话终端。
  // 注意与 TabBar 全屏按钮区分：全屏是 window.open('#/focus/...') 开独立浏览器标签页。
  const openInChildWindow = (session: SessionSummary) => {
    capture({ clientX: context?.x ?? 0, clientY: context?.y ?? 0 })
    setChildWindowSession(session)
  }
  const contextSession = context ? sessions.find((session) => session.id === context.sessionId) : undefined

  // 空白菜单动作：创建入口复用弹窗，刷新/导出均走真实 API。
  const runBlankAction = (action: BlankMenuAction) => {
    if (action === 'refresh') { void syncSessions(); return }
    if (action === 'export-all') { void exportSessions(); return }
    // 创建类入口：派发事件并带上空白处点击坐标，供弹窗做「从点击处展开」动画
    window.dispatchEvent(new CustomEvent('termdeck:create-session', {
      detail: { action, x: blankMenu?.x ?? 0, y: blankMenu?.y ?? 0 },
    }))
  }

  const showBlankMenu = (event: React.MouseEvent<HTMLDivElement>) => {
    // 会话项与分组标题有自己的菜单，事件已 stopPropagation；这里只处理真正空白处
    event.preventDefault()
    closeMenu()
    setBlankMenu({ x: event.clientX, y: event.clientY })
  }

  return <div className="conversation-list" data-testid="session-sidebar" aria-label={t("会话侧栏")} onContextMenu={showBlankMenu}>
    <header className="header">
      <span className="session-heading">
        <button type="button" className="select-mutil" data-testid="session-select" aria-pressed={selectionMode}
          onClick={() => { closeMenu(); setEditing(undefined); setSelectionMode(!selectionMode); setConfirmDelete(false) }}>{t("选择")}</button>
        <button type="button" className="session-tool" data-testid="session-sync" disabled={syncing} aria-busy={syncing}
          title={syncing ? t("同步中") : t("同步会话")} aria-label={syncing ? t("同步中") : t("同步会话")} onClick={syncSessions}>
          <span className={syncing ? 'session-sync-spinning' : 'session-sync-icon'} data-testid={syncing ? 'session-sync-spinning' : undefined}><IconSync /></span>
        </button>
        <button type="button" className="session-tool" data-testid="session-collapse-all" aria-pressed={allCollapsed}
          title={allCollapsed ? t("全部展开") : t("全部折叠")} aria-label={allCollapsed ? t("全部展开") : t("全部折叠")}
          onClick={() => setCollapsedGroups(allCollapsed ? [] : groups)}><IconVerticalAlignMiddle /></button>
      </span>
    </header>
    <div className="search">
      <label className="session-search-field"><IconSearch />
        <input type="search" value={query} data-testid="session-search" aria-label={t("搜索会话")} placeholder={t("搜索会话")} autoComplete="off"
          onChange={(event) => { setQuery(event.target.value); closeMenu() }} />
      </label>
    </div>
    {selectionMode && <div className="session-select-bar" data-testid="session-select-bar">
      <span data-testid="session-select-count" aria-live="polite">{t('已选 {count} 项', { count: selected.size })}</span>
      <button type="button" data-testid="session-select-all" onClick={() => { setSelectedSessionIds(sessions.map((session) => session.id)); setConfirmDelete(false) }}>{t("全选")}</button>
      <button type="button" data-testid="session-select-delete" disabled={!selected.size} onClick={() => setConfirmDelete(true)}>{t("删除所选")}</button>
      <button type="button" data-testid="session-select-cancel" onClick={finishSelection}>{t("取消")}</button>
      {confirmDelete && <div className="session-select-confirm" data-testid="session-select-confirm" role="group" aria-label={t("确认删除所选会话")}>
        <span>{t('删除所选 {count} 个会话？', { count: selected.size })}</span>
        <button type="button" data-testid="session-select-delete-confirm" disabled={mutating} onClick={() => { void deleteSelected() }}>{t("确认删除")}</button>
        <button type="button" data-testid="session-select-delete-back" onClick={() => setConfirmDelete(false)}>{t("返回")}</button>
      </div>}
    </div>}
    <div className="outer-wrapper" onScroll={closeMenu}>
      {sessionsError ? <div data-testid="session-load-error" role="alert"><p>{sessionsError}</p><button type="button" data-testid="session-retry" onClick={() => { void syncSessions() }}>{t("重试")}</button></div>
        : sessionsLoading ? <p data-testid="session-loading" role="status" aria-busy="true">{t("加载中…")}</p>
        : visibleSessions.length ? selectionMode ? <div className="session-tree" data-testid="session-tree">
        {visibleGroups.map(([group, items]) => <section className="conversation-group" data-testid={`session-group-${group}`} key={group}>
          <button type="button" className="toggleBtn-wrapper" data-testid={`session-group-toggle-${group}`} aria-expanded={!collapsed.has(group)} onClick={() => toggleGroup(group)}>
            <span className="group-name">{group}</span><span className="group-meta"><span className="group-count">{items.length}</span>
              <IconCaretRight className={`group-caret${collapsed.has(group) ? '' : ' is-expanded'}`} /></span>
          </button>
          {renderGroupActions(group)}
          <div className={`inner-wrapper${collapsed.has(group) ? ' is-collapsed' : ''}`} data-testid={`session-group-items-${group}`} aria-hidden={collapsed.has(group)}>
            <div className="inner-list">
            {items.map((session) => <label key={session.id} className={`session-item session-select-item${selected.has(session.id) ? ' is-selected' : ''}`} data-testid={`session-item-${session.id}`}>
              <input type="checkbox" data-testid={`session-check-${session.id}`} aria-label={t('选择 {name}', { name: session.name })} checked={selected.has(session.id)} onChange={() => toggleSelection(session.id)} />
              <span className="session-text"><IconDesktop className="session-type-icon" style={{ color: iconColors[session.id] ?? 'var(--text-secondary)' }} /><span className="session-name">{session.name}</span></span>
            </label>)}
            </div>
          </div>
        </section>)}
      </div> : <SessionTree sessions={visibleSessions} collapsed={collapsed} activeSessionId={activeSessionId}
        renderGroupActions={renderGroupActions} onToggle={toggleGroup}
        onOpen={openTab} onContextMenu={showMenu} onReorder={reorder} editing={editing}
        onRenameChange={(name) => setEditing((previous) => previous ? { ...previous, name } : previous)}
        onRenameConfirm={confirmRename} onRenameCancel={() => setEditing(undefined)} iconColors={iconColors} reconnectStatuses={reconnectStatuses} />
        : <p className="session-empty" data-testid="session-empty" role="status">{query.trim() ? t("无匹配会话") : t("暂无会话")}</p>}
    </div>
    {groupAction && <AdvancedPanelFrame title={groupAction.kind === 'rename' ? t("重命名分组") : t("确认删除分组")} testId="group-dialog" size="narrow" onClose={() => { if (!groupBusy) setGroupAction(null) }}>
      {/* 重命名：标题已说明意图，只留输入框；删除：必须写清「会话不会被删」这一关键后果。 */}
      {groupAction.kind === 'delete' && <p className="td-dialog-note">{t('确认删除「{group}」分组？会话将移动到目标分组，不会删除会话。', { group: groupAction.name })}</p>}
      <input
        className="td-dialog-input"
        data-testid="group-target"
        aria-label={groupAction.kind === 'rename' ? t("新名称") : t("移动到目标分组")}
        placeholder={groupAction.kind === 'delete' ? t("移动到目标分组") : t("分组名称")}
        disabled={groupBusy}
        spellCheck={false}
        autoComplete="off"
        value={groupValue}
        onChange={event => setGroupValue(event.target.value)}
        onKeyDown={event => { if (event.key === 'Enter' && !groupBusy) { event.preventDefault(); void changeGroup() } }}
      />
      {/* 候选分组只在「删除分组」（要选移动到哪）时给；重命名就是打字，别加噪音。 */}
      {groupAction.kind === 'delete' && groupSuggestions.length > 0 && <div className="td-dialog-suggest">
        {groupSuggestions.map(name => <button key={name} type="button" className="td-dialog-chip" data-testid={`group-suggest-${name}`} disabled={groupBusy} onClick={() => setGroupValue(name)}>{name}</button>)}
      </div>}
      {groupError && <p className="td-dialog-error" role="alert" data-testid="group-error">{groupError}</p>}
      {/* 底部按钮右对齐：取消在左、主操作在右（与「重命名工作区」等弹窗一致）。 */}
      <div className="td-dialog-actions">
        <button type="button" className="session-modal-button" data-testid="group-cancel" disabled={groupBusy} onClick={() => setGroupAction(null)}>{t("取消")}</button>
        <button type="button" className="session-modal-button session-modal-button-primary" data-testid="group-confirm" disabled={groupBusy} onClick={() => void changeGroup()}>{groupBusy ? t("提交中…") : t("确认")}</button>
      </div>
    </AdvancedPanelFrame>}
    {context && contextSession && <SessionContextMenu key={`${context.sessionId}-${context.x}-${context.y}`} session={contextSession} x={context.x} y={context.y} onClose={closeMenu}
      onEdit={editSession}
      onConnect={openTab}
      onOpenWindow={openInChildWindow}
      onRename={(session) => setEditing({ sessionId: session.id, name: session.name })}
      onDelete={deleteSession}
      onRefresh={() => { void syncSessions() }}
      onExport={exportSession}
      onClone={copySession}
      onColor={changeIcon} />}
    {logSession && <SessionLogPanel key={logSession.id} session={logSession} onClose={closeLog} />}
    {groupMenu && <GroupMenu key={`${groupMenu.group}-${groupMenu.x}`} group={groupMenu.group}
      anchor={{ x: groupMenu.x, y: groupMenu.y }}
      onRename={() => startGroupAction('rename', groupMenu.group)}
      onDelete={() => startGroupAction('delete', groupMenu.group)}
      onClose={() => setGroupMenu(null)} />}
    {/* 编辑会话：复用创建会话的同一个模态框，只切 mode 与预填值。
        必须常驻渲染并用 open 控制：条件渲染会在关闭时立刻卸载，
        组件内部的 is-closing 淡出与延迟卸载就来不及执行。 */}
    <SessionModal
      open={!!editingSession}
      mode="edit"
      origin={origin}
      sessionId={editingSession?.id}
      initial={editingSession ? { ...editingSession } : undefined}
      onCancel={() => setEditingSession(null)}
      onSubmit={(draft) => {
        if (!editingSession) return
        setEditingSession(null)
        notify('success', '编辑会话', t('会话 {name} 已更新', { name: draft.name }))
      }}
    />
    {/* 分组内新建：同一个弹窗的 create 模式，只把分组名预填进去。 */}
    <SessionModal
      open={!!creatingGroup}
      mode="create"
      initial={creatingGroup ? { group: creatingGroup } : undefined}
      onCancel={() => setCreatingGroup(null)}
      onSubmit={(draft) => {
        if (!creatingGroup) return
        setCreatingGroup(null)
        notify('success', '新建会话', t('会话 {name} 已创建', { name: draft.name }))
      }}
    />
    {blankMenu && (
      <SidebarBlankMenu x={blankMenu.x} y={blankMenu.y} onAction={runBlankAction} onClose={() => setBlankMenu(null)} />
    )}
    {childWindowSession && (
      <ChildWindowModal
        sessionId={childWindowSession.id}
        title={childWindowSession.name}
        host={childWindowSession.host}
        port={childWindowSession.port}
        user={childWindowSession.user}
        origin={origin}
        onClose={() => setChildWindowSession(null)}
      />
    )}
  </div>
}
