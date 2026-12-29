// AppShell：主界面骨架装配。.main-content > .win-component + .multipane.layout-v 结构。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 本文件只负责布局骨架与区域装配，具体区域实现由各自文件承担（见 DELIVERY-PLAN §3 写入边界）。
//  2. 侧栏折叠依赖 --sidebar-width 变量，改宽度必须同时改 layout.css 的 transition。
//  3. 新增区域必须同时给 data-testid，Agent 依赖它定位。
//  4. 「初始口令」提示走右上角常驻 toast（不自动消失，点击关闭），不要退回内联横条：
//     横条会挤占布局高度，且与其它提醒样式分叉。
import { useEffect, useState } from 'react'
import TitleBar from './TitleBar'
import TabBar from './TabBar'
import SessionSidebar from '../sessions/SessionSidebar'
import HostKeyDialog from '../sessions/HostKeyDialog'
import HomeQuickEntry from '../pages/HomeQuickEntry'
import TerminalView from '../terminal/TerminalView'
import { IconMenuFold, IconMenuUnfold } from '../icons'
import { useWorkspace } from '../sessions/store'
import { api } from '../lib/api'
import { ApiError, errorMessage } from '../lib/api'
import { tdToast } from '../lib/toast'
import { useNavigate } from 'react-router-dom'
import { useT } from '../lib/i18n'
import { retainSessionSftpStore } from '../sftp/sftpStore'

const SIDEBAR_MIN = 180
const SIDEBAR_MAX = 420
const SIDEBAR_DEFAULT = 200
// 实测：折叠后侧栏宽度为 42px（不是 0），用于容纳折叠按钮
const SIDEBAR_COLLAPSED = 42

export default function AppShell() {
  const t = useT()
  const sessions = useWorkspace((s) => s.sessions)
  const tabs = useWorkspace((s) => s.tabs)
  const activeTabId = useWorkspace((s) => s.activeTabId)
  const split = useWorkspace((s) => s.split)
  const view = useWorkspace((s) => s.view)
  const refreshSessions = useWorkspace((s) => s.refreshSessions)
  const resetWorkspace = useWorkspace((s) => s.resetWorkspace)
  const navigate = useNavigate()
  const [authState, setAuthState] = useState<'loading' | 'ready' | 'error'>('loading')
  const [authError, setAuthError] = useState('')
  const [passwordNotice, setPasswordNotice] = useState(false)
  useEffect(() => {
    const updated = () => { setPasswordNotice(false); tdToast.dismiss('initial-password') }
    window.addEventListener('termdeck:password-updated', updated)
    return () => window.removeEventListener('termdeck:password-updated', updated)
  }, [])
  // 初始口令提示：右上角常驻，只有点击「关闭」才消失（见 lib/toast.tsx sticky）。
  // 「每个实例只提醒一次」由引擎侧内存标记保证：提示一渲染出来就 ack，
  // 之后刷新页面、重开标签页都不再弹；引擎重启后标记复位才会重新提示。
  useEffect(() => {
    if (!passwordNotice) return
    tdToast.sticky('initial-password', <span data-testid="account-default-password-notice">{t('当前为初始口令，请尽快在设置中修改')}</span>, {
      dismissLabel: <span data-testid="account-default-password-dismiss">{t('关闭')}</span>,
    })
    void api.auth.ackPasswordNotice().catch(() => { /* ack 失败只影响下次是否重复提示，不阻断界面。 */ })
  }, [passwordNotice, t])
  const [authAttempt, setAuthAttempt] = useState(0)
  const [collapsed, setCollapsed] = useState(false)
  const [sidebarWidth, setSidebarWidth] = useState(SIDEBAR_DEFAULT)
  const [dragging, setDragging] = useState(false)
  // 标签仍在后台时保留 SFTP 会话 store，保证本机分块上传和原生下载不因切换标签被中断。
  const tabSessionKey = Array.from(new Set(tabs.map(tab => tab.sessionId))).join('\0')
  useEffect(() => {
    const releases = tabSessionKey ? tabSessionKey.split('\0').map(sessionId => retainSessionSftpStore(sessionId)) : []
    return () => { releases.forEach(release => release()) }
  }, [tabSessionKey])

  // Alt+Shift+B 走事件而不是全局 DOM 查询，折叠状态仍由 AppShell 独占。
  useEffect(() => {
    const toggle = () => setCollapsed((value) => !value)
    window.addEventListener('termdeck:toggle-sidebar', toggle)
    return () => window.removeEventListener('termdeck:toggle-sidebar', toggle)
  }, [])

  useEffect(() => {
    let active = true
    const unauthorized = () => { resetWorkspace(); navigate('/login', { replace: true }) }
    window.addEventListener('termdeck:unauthorized', unauthorized)
    setAuthState('loading')
    // GET /api/auth/me 必须先于受保护列表请求；网络故障不是未登录。
    api.auth.accountStatus().then(async (account) => {
      if (!active) return
      setPasswordNotice(account.passwordNotice === true)
      setAuthState('ready')
      try { await refreshSessions() } catch { /* 列表错误由 store / 侧栏展示。 */ }
    }).catch((error: unknown) => {
      if (!active) return
      if (error instanceof ApiError && error.status === 401) unauthorized()
      else { setAuthError(errorMessage(error)); setAuthState('error') }
    })
    return () => { active = false; window.removeEventListener('termdeck:unauthorized', unauthorized) }
  }, [navigate, refreshSessions, resetWorkspace, authAttempt])

  // 侧栏拖拽：与 .multipane-resizer 行为一致（拖动时禁用文本选择）
  useEffect(() => {
    if (!dragging) return
    const onMove = (e: MouseEvent) => {
      const next = Math.min(SIDEBAR_MAX, Math.max(SIDEBAR_MIN, e.clientX))
      setSidebarWidth(next)
    }
    const onUp = () => setDragging(false)
    window.addEventListener('mousemove', onMove)
    window.addEventListener('mouseup', onUp)
    document.body.style.userSelect = 'none'
    document.body.style.cursor = 'col-resize'
    return () => {
      window.removeEventListener('mousemove', onMove)
      window.removeEventListener('mouseup', onUp)
      document.body.style.userSelect = ''
      document.body.style.cursor = ''
    }
  }, [dragging])

  const activeTab = tabs.find((t) => t.id === activeTabId) ?? null
  const secondaryTab = split !== 'none' ? (tabs.find((t) => t.id !== activeTabId) ?? null) : null
  // 最大化标签页存在时独占终端区，忽略分屏
  // view === 'home' 时强制回首页；否则按激活标签渲染（含分屏）
  const panes = view === 'home' ? [] : [activeTab, secondaryTab].filter((t): t is NonNullable<typeof t> => t !== null)

  const bodyStyle =
    split === 'none'
      ? undefined
      : {
          gridTemplateColumns: split === 'horizontal' ? '1fr 1fr' : '1fr',
          gridTemplateRows: split === 'vertical' ? '1fr 1fr' : '1fr',
        }

  if (authState === 'loading') return <div className="main-content" data-testid="app-loading" aria-busy="true" />
  if (authState === 'error') return <div className="main-content" data-testid="session-load-error" role="alert">
    <p>{authError}</p><button type="button" data-testid="session-retry" onClick={() => setAuthAttempt((value) => value + 1)}>重试</button>
  </div>

  return (
    <div className="main-content" data-testid="app-shell">
      <TitleBar
        collapsed={collapsed}
        onToggleSidebar={() => setCollapsed((v) => !v)}
      />

      <div className="multipane layout-v" data-testid="main-multipane">
        <aside
          className={`sidebar${collapsed ? ' is-collapsed' : ''}`}
          style={{ width: collapsed ? SIDEBAR_COLLAPSED : sidebarWidth }}
          data-testid="sidebar"
          aria-hidden={collapsed}
        >
          <SessionSidebar />
          {/* 实测：折叠按钮固定在侧栏右上角，折叠后随侧栏一起移到 x=2 */}
          <button
            className="sidebar-menu-icon"
            type="button"
            data-testid="sidebar-collapse-toggle"
            aria-label={collapsed ? '展开侧栏' : '折叠侧栏'}
            aria-expanded={!collapsed}
            onClick={() => setCollapsed((v) => !v)}
          >
            {collapsed ? <IconMenuUnfold size={18} /> : <IconMenuFold size={18} />}
          </button>
        </aside>

        <div
          className={`multipane-resizer${dragging ? ' is-dragging' : ''}`}
          data-testid="sidebar-resizer"
          role="separator"
          aria-orientation="vertical"
          onMouseDown={() => setDragging(true)}
        />

        <div className="content-wrapper" data-testid="content-wrapper">
          <TabBar />

          <div className="body-wrapper" data-testid="body-wrapper">
            <div className="body" style={bodyStyle} data-testid="body">
              {panes.length === 0 ? (
                <HomeQuickEntry sessions={sessions} />
              ) : (
                panes.map((t) => {
                  // 状态栏要显示 host:port 与 user@name，从会话列表反查后传给终端面板
                  const owner = sessions.find((s) => s.id === t.sessionId)
                  return (
                    <section className="terminal-pane" key={t.id} data-testid={`pane-${t.id}`}>
                      <TerminalView
                        tabId={t.id}
                        title={t.title}
                        sessionId={t.sessionId}
                        host={owner?.host}
                        port={owner?.port}
                        user={owner?.user}
                      />
                    </section>
                  )
                })
              )}
            </div>
          </div>
        </div>
      </div>
      <HostKeyDialog />
    </div>
  )
}
