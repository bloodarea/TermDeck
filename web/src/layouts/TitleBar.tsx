// 标题栏与顶部菜单，对应 .win-component。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. Logo 使用用户设计稿（明/暗两套），由 <Logo> 按主题自动切换，不要再改回内联 SVG。
//  2. 浏览器不支持 Electron 的窗口拖拽与控制行为，窗口三键仅为视觉复现。
import { useEffect, useRef, useState } from 'react'
import type { KeyboardEvent as ReactKeyboardEvent } from 'react'
import AboutDialog, { ShortcutsDialog, PrivacyDialog } from '../components/AboutDialog'
import FeedbackDialog from '../components/FeedbackDialog'
import UpdateDialog from '../components/UpdateDialog'
import SessionModal from '../sessions/SessionModal'
import TelnetModal from '../sessions/TelnetModal'
import SerialModal from '../sessions/SerialModal'
import { useWorkspace } from '../sessions/store'
import SettingsPanel from '../panels/SettingsPanel'
import { useModalOrigin } from '../lib/modalOrigin'
import QuickCommandPanel from '../panels/QuickCommandPanel'
import PortForwardPanel from '../panels/PortForwardPanel'
import SessionLogsPanel from '../panels/SessionLogsPanel'
import {
  IconMoon,
  IconSun,
} from '../icons'
import Logo from '../components/Logo'
import { useTheme } from '../lib/theme'
import { usePreferences } from '../lib/preferences'
import { api, ApiError, errorMessage, safeOptions, type ImportResult } from '../lib/api'
import { tdToast } from '../lib/toast'
import BatchCommandPanel from '../panels/BatchCommandPanel'
import { bindShortcuts } from '../lib/shortcuts'
import { useT } from '../lib/i18n'
import { useNavigate } from 'react-router-dom'
import '../styles/titlebar.css'

type TitleBarProps = {
  /** 保留接口兼容；折叠按钮已按实测移入侧栏内（AppShell），标题栏不再使用 */
  collapsed?: boolean
  onToggleSidebar?: () => void
}

// 顶部菜单：用户明确移除「云同步」「支持」「分享」，保留 4 项。
// 实测依据：docs/internal/research/ 下的菜单实测记录 §1
type MenuKey = 'session' | 'settings' | 'commands' | 'help'

const menuItems = [
  { key: 'session', testId: 'session', label: '会话' },
  { key: 'settings', testId: 'settings', label: '设置' },
  { key: 'commands', testId: 'commands', label: '快捷命令' },
  { key: 'help', testId: 'help', label: '帮助' },
] as const

// 下拉内容严格照实测：会话 5 项、帮助 4 项
const dropdownItems: Record<MenuKey, readonly { id: string; label: string }[]> = {
  session: [
    { id: 'new-ssh', label: '创建SSH会话' },
    { id: 'new-telnet', label: '创建Telnet会话' },
    { id: 'new-serial', label: '创建串口会话' },
    { id: 'new-local', label: '创建本地会话' },
    { id: 'import-file', label: '从文件中导入' },
    { id: 'port-forward', label: '端口转发' },
    { id: 'session-logs', label: '会话日志' },
    { id: 'logout', label: '退出登录' },
  ],
  settings: [],
  commands: [],
  help: [
    { id: 'about', label: '关于' },
    { id: 'check-update', label: '检测更新' },
    { id: 'shortcuts', label: '快捷键' },
    { id: 'feedback', label: '反馈' },
    { id: 'privacy', label: '隐私协议' },
  ],
}

function AppLogo() {
  return <Logo size={24} source={64} className="app-logo" testId="titlebar-logo" />
}

type InfoDialog = 'about' | 'shortcuts' | 'privacy' | null

export const localSessionPayload = (name = '本地终端') => ({
  protocol: 'local' as const, name, group: '默认', color: '', remark: '',
  encoding: 'utf-8', agentAllowed: false, options: {},
})

export default function TitleBar(_props: TitleBarProps) {
  const t = useT()
  const importResultMessage = (result: ImportResult) => {
    const skipped = Array.isArray(result.skipped) ? result.skipped : []
    const summary = t('导入结果：新增 {created}，更新 {updated}，跳过 {skipped}，失败 {failed}', {
      created: result.created ?? result.imported ?? 0, updated: result.updated ?? 0,
      skipped: Array.isArray(result.skipped) ? result.skipped.length : result.skipped ?? 0,
      failed: result.errors?.length ?? 0,
    })
    const reasons = [...skipped.map(item => ({ index: item.index, reason: item.reason })), ...(result.errors ?? []).map(item => ({ index: item.index, reason: item.message }))]
    return [summary, ...reasons.map(item => t('第 {index} 项：{reason}', { index: item.index + 1, reason: item.reason }))].join('；')
  }
  const [importResult, setImportResult] = useState('')
  const [importing, setImporting] = useState(false)
  const importOperation = useRef(false)
  // 导入结果可能很长（逐项失败原因），用右上角常驻提示承载：不自动消失，必须点「关闭」。
  useEffect(() => {
    if (!importResult) return
    tdToast.sticky(
      'import-result',
      <span data-testid="import-result" style={{ whiteSpace: 'pre-wrap' }}>{importResult}</span>,
      { dismissLabel: <span data-testid="import-dismiss">{t('关闭')}</span> },
    )
  }, [importResult, t])
  const [openMenu, setOpenMenu] = useState<MenuKey | null>(null)
  const navigate = useNavigate()
  const refreshSessions = useWorkspace((state) => state.refreshSessions)
  const resetWorkspace = useWorkspace((state) => state.resetWorkspace)
  const [loggingOut, setLoggingOut] = useState(false)
  const logout = async () => {
    if (loggingOut) return
    setLoggingOut(true)
    try { await api.auth.logout(); resetWorkspace(); navigate('/login', { replace: true }) }
    catch (error) {
      if (error instanceof ApiError && error.status === 401) { resetWorkspace(); navigate('/login', { replace: true }) }
      else notify(errorMessage(error))
    }
    finally { setLoggingOut(false) }
  }
  const importFile = async (file: File) => {
    if (importOperation.current) return
    // 新一次导入要允许重新弹出结果提醒（上一次已关闭的 id 记忆必须清掉）。
    importOperation.current = true; setImporting(true); setImportResult(''); tdToast.reset('import-result')
    try {
      if (file.size > 16 * 1024 * 1024) throw new Error('导入文件不能超过 16MB')
      const value: unknown = JSON.parse(await file.text())
      // Both TermDeck envelopes and bare arrays/objects are parsed only as data.
      if (typeof value !== 'object' || value === null) throw new Error('导入文件必须为 JSON 对象或数组')
      const payload = safeOptions({ value }).value
      const result = await api.sessions.importAll(payload)
      setImportResult(importResultMessage(result))
      try { await refreshSessions() } catch (error) { setImportResult(`${importResultMessage(result)}；${t('列表刷新失败：{error}', { error: errorMessage(error) })}`) }
    } catch (error) { setImportResult(t('导入失败：{error}', { error: errorMessage(error) })) }
    finally { importOperation.current = false; setImporting(false) }
  }
  const [sessionOpen, setSessionOpen] = useState(false)
  const [telnetOpen, setTelnetOpen] = useState(false)
  const [serialOpen, setSerialOpen] = useState(false)
  // Telnet / Serial 与 SSH 用同一套「从点击处展开」动画
  const telnetOrigin = useModalOrigin()
  const serialOrigin = useModalOrigin()
  const blankOrigin = useModalOrigin()
  const sessionOrigin = useModalOrigin()
  // 侧栏空白菜单触发的创建请求
  useEffect(() => {
    const handler = (event: Event) => {
      const detail = (event as CustomEvent<{ action: string; x: number; y: number }>).detail
      const action = detail.action
      // 用侧栏空白处的真实点击坐标作为展开原点
      const point = { clientX: detail.x, clientY: detail.y }
      blankOrigin.capture(point)
      if (action === 'new-ssh') { sessionOrigin.capture(point); setSessionOpen(true) }
      else if (action === 'new-telnet') { telnetOrigin.capture(point); setTelnetOpen(true) }
      else if (action === 'new-serial') { serialOrigin.capture(point); setSerialOpen(true) }
      // 创建本地会话：直接新增一个本地终端标签页，不弹模态框
      else if (action === 'new-local') void createLocalSession('本地终端')
    }
    window.addEventListener('termdeck:create-session', handler)
    return () => window.removeEventListener('termdeck:create-session', handler)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const importInputRef = useRef<HTMLInputElement>(null)
  const openTab = useWorkspace((s) => s.openTab)
  const localBusy = useRef(false)
  const [creatingLocal, setCreatingLocal] = useState(false)
  const createLocalSession = async (name = '本地终端') => {
    if (localBusy.current) return
    localBusy.current = true
    setCreatingLocal(true)
    try {
      const { session } = await api.sessions.create(localSessionPayload(name))
      let warning = ''
      try { await refreshSessions() } catch (error) { if (error instanceof ApiError && error.status === 401) return; warning = `；${t('列表刷新失败：{error}', { error: errorMessage(error) })}` }
      useWorkspace.setState((state) => ({ sessions: [...state.sessions.filter((item) => item.id !== session.id), session] }))
      openTab(session)
      notify(`${t('本地会话已创建')}${warning}`)
    } catch (error) { notify(t('创建本地会话失败：{error}', { error: errorMessage(error) })) }
    finally { localBusy.current = false; setCreatingLocal(false) }
  }
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [advancedPanel, setAdvancedPanel] = useState<{ kind: 'forward' | 'logs'; sessionId: string } | null>(null)
  const advancedSessions = useWorkspace(state => state.sessions)
  const openAdvanced = (kind: 'forward' | 'logs') => {
    const state = useWorkspace.getState()
    const sessionId = state.tabs.find(tab => tab.id === state.activeTabId)?.sessionId
    const session = state.sessions.find(item => item.id === sessionId)
    if (!session || (session.protocol ?? 'ssh') !== 'ssh') { notify(t('请先打开一个 SSH 会话标签页')); return }
    setSettingsOpen(false); setCommandsOpen(false)
    setAdvancedPanel({ kind, sessionId: session.id })
  }
  useEffect(() => {
    if (advancedPanel && !advancedSessions.some(session => session.id === advancedPanel.sessionId)) setAdvancedPanel(null)
  }, [advancedSessions, advancedPanel])
  useEffect(() => {
    const openLogs = (event: Event) => {
      const sessionId = (event as CustomEvent<{ sessionId: string }>).detail?.sessionId
      const session = useWorkspace.getState().sessions.find(item => item.id === sessionId)
      if (!session || (session.protocol ?? 'ssh') !== 'ssh') return
      setSettingsOpen(false); setCommandsOpen(false); setAdvancedPanel({ kind: 'logs', sessionId: session.id })
    }
    window.addEventListener('termdeck:session-logs', openLogs)
    return () => window.removeEventListener('termdeck:session-logs', openLogs)
  }, [])
  // 记录模态框触发点，实现「从点击处向中央展开」的动画
  const settingsOrigin = useModalOrigin()
  const [commandsOpen, setCommandsOpen] = useState(false)
  const [batchOpen, setBatchOpen] = useState(false)
  // 启动令牌门禁开启时（便捷模式）没有登录界面，「退出登录」会立刻被门禁挡回，因此隐藏该项。
  const [tokenGate, setTokenGate] = useState(false)
  useEffect(() => {
    let active = true
    api.auth.me().then(({ tokenGate: gate }) => { if (active) setTokenGate(Boolean(gate)) }).catch(() => { /* 未登录时忽略 */ })
    return () => { active = false }
  }, [])
  // 标签循环：首页或无活动标签时从头/尾开始；只有一个标签时保持不变。
  const cycleTab = (offset: number) => {
    const state = useWorkspace.getState()
    if (!state.tabs.length) return
    const index = state.tabs.findIndex((tab) => tab.id === state.activeTabId)
    const next = index < 0
      ? state.tabs[offset > 0 ? 0 : state.tabs.length - 1]
      : state.tabs[(index + offset + state.tabs.length) % state.tabs.length]
    state.activateTab(next.id)
  }
  useEffect(() => {
    const openBatch = () => { setCommandsOpen(false); setSettingsOpen(false); setAdvancedPanel(null); setBatchOpen(true) }
    window.addEventListener('termdeck:batch-commands', openBatch)
    const unbind = bindShortcuts(document, {
      commands: () => { setOpenMenu(null); setSettingsOpen(false); setBatchOpen(false); setAdvancedPanel(null); setCommandsOpen(true) },
      settings: () => { setOpenMenu(null); setCommandsOpen(false); setBatchOpen(false); setAdvancedPanel(null); setSettingsOpen(true) },
      newSession: () => {
        setOpenMenu(null)
        window.dispatchEvent(new CustomEvent('termdeck:create-session', { detail: { action: 'new-ssh', x: Math.round(window.innerWidth / 2), y: 96 } }))
      },
      toggleSidebar: () => { window.dispatchEvent(new CustomEvent('termdeck:toggle-sidebar')) },
      closeTab: () => {
        const state = useWorkspace.getState()
        if (state.activeTabId) state.closeTab(state.activeTabId)
      },
      nextTab: () => cycleTab(1),
      prevTab: () => cycleTab(-1),
      sftp: () => {
        const state = useWorkspace.getState(), tabId = state.activeTabId
        if (!tabId) { notify(t('请先打开 SSH 会话')); return }
        const tab = state.tabs.find(item => item.id === tabId)
        const session = state.sessions.find(item => item.id === tab?.sessionId)
        if (!session || (session.protocol ?? 'ssh') !== 'ssh') { notify(t('当前会话不支持 SFTP')); return }
        state.activateTab(tabId)
        state.setViewMode(tabId, 'sftp')
      },
      clear: () => {
        const tabId = useWorkspace.getState().activeTabId
        const pane = Array.from(document.querySelectorAll<HTMLElement>('.terminal-pane')).find(element => element.dataset.testid === `pane-${tabId}`)
        pane?.querySelector<HTMLButtonElement>('[data-testid="terminal-clear"]')?.click()
      },
    })
    return () => { window.removeEventListener('termdeck:batch-commands', openBatch); unbind() }
  }, [])
  const [infoDialog, setInfoDialog] = useState<InfoDialog>(null)
  const [feedbackOpen, setFeedbackOpen] = useState(false)
  const [updateOpen, setUpdateOpen] = useState(false)
  const menuRef = useRef<HTMLElement>(null)
  const focusOnOpen = useRef<'first' | 'last' | null>(null)
  const theme = useTheme((s) => s.theme)
  const toggleTheme = useTheme((s) => s.toggle)
  // 主题以服务端偏好为唯一持久化来源：本地切完立刻写回，
  // 否则打开「设置」时会重新读取服务端旧值，把界面强行改回上一次的主题。
  const changeTheme = () => {
    toggleTheme()
    void usePreferences.getState().save({ theme: useTheme.getState().theme }).catch(() => {
      // 写回失败不影响本地观感，下次进入设置时会以服务端值为准
    })
  }

  const focusTrigger = (key: MenuKey) => {
    menuRef.current?.querySelector<HTMLButtonElement>(`[data-testid="titlebar-menu-${key}"]`)?.focus()
  }

  useEffect(() => {
    if (!openMenu) return
    if (focusOnOpen.current) {
      const items = menuRef.current?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')
      const index = focusOnOpen.current === 'last' ? (items?.length ?? 1) - 1 : 0
      items?.[index]?.focus()
      focusOnOpen.current = null
    }
    const handleOutside = (event: PointerEvent) => {
      const activeEntry = menuRef.current?.querySelector(`#titlebar-menu-entry-${openMenu}`)
      if (event.target instanceof Node && !activeEntry?.contains(event.target)) setOpenMenu(null)
    }
    const handleEscape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      event.preventDefault()
      setOpenMenu(null)
      focusTrigger(openMenu)
    }
    document.addEventListener('pointerdown', handleOutside)
    document.addEventListener('keydown', handleEscape)
    return () => {
      document.removeEventListener('pointerdown', handleOutside)
      document.removeEventListener('keydown', handleEscape)
    }
  }, [openMenu])

  // 顶栏的轻提示统一走右上角提醒（见 lib/toast.tsx），不再自绘浮层。
  const notify = (message: string) => tdToast.info(<span data-testid="titlebar-toast">{message}</span>, { id: 'titlebar-toast' })

  const toggleMenu = (key: MenuKey, event?: { currentTarget?: Element | null; clientX?: number; clientY?: number }) => {
    if (key === 'session' || key === 'help') {
      setOpenMenu((current) => (current === key ? null : key))
      return
    }
    setOpenMenu(null)
    setBatchOpen(false)
    // 三个浮层互斥：打开任一个前先关闭其余，避免抽屉叠加
    if (key === 'settings') {
      setCommandsOpen(false)
      if (!settingsOpen && event) settingsOrigin.capture(event)
      setSettingsOpen((v) => !v)
    }
    if (key === 'commands') {
      setSettingsOpen(false)
      setCommandsOpen((v) => !v)
    }
  }

  const handleTriggerKey = (event: ReactKeyboardEvent<HTMLButtonElement>, key: MenuKey) => {
    if (key !== 'session' && key !== 'help') return
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault()
      if (openMenu === key) {
        const items = menuRef.current?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')
        items?.[event.key === 'ArrowUp' ? items.length - 1 : 0]?.focus()
      } else {
        focusOnOpen.current = event.key === 'ArrowUp' ? 'last' : 'first'
        setOpenMenu(key)
      }
    }
  }

  const handleMenuKey = (event: ReactKeyboardEvent<HTMLUListElement>) => {
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return
    event.preventDefault()
    const items = Array.from(event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="menuitem"]'))
    const current = items.indexOf(document.activeElement as HTMLButtonElement)
    const next = event.key === 'Home' ? 0 : event.key === 'End' ? items.length - 1
      : (current + (event.key === 'ArrowUp' ? -1 : 1) + items.length) % items.length
    items[next]?.focus()
  }

  const activateItem = (key: MenuKey, id: string, event?: { currentTarget?: Element | null; clientX?: number; clientY?: number }) => {
    setOpenMenu(null)
    // Restore a durable opener before the menu item is unmounted; dialogs restore to this button.
    focusTrigger(key)
    if (key === 'session') {
      if (id === 'new-ssh') { if (event) sessionOrigin.capture(event); setSessionOpen(true) }
      else if (id === 'new-telnet') { if (event) telnetOrigin.capture(event); setTelnetOpen(true) }
      else if (id === 'new-serial') { if (event) serialOrigin.capture(event); setSerialOpen(true) }
      else if (id === 'new-local') void createLocalSession('本地终端')
      else if (id === 'port-forward') openAdvanced('forward')
      else if (id === 'session-logs') openAdvanced('logs')
      else if (id === 'import-file') importInputRef.current?.click()
      else if (id === 'logout') void logout()
    } else if (id === 'feedback') setFeedbackOpen(true)
    else if (id === 'check-update') setUpdateOpen(true)
    else if (id === 'about' || id === 'shortcuts' || id === 'privacy') setInfoDialog(id)
  }

  return (
    <header className="win-component" data-testid="titlebar">
      <AppLogo />

      <nav
        ref={menuRef}
        className="win-menu"
        aria-label={t("主菜单")}
        onBlur={(event) => {
          if (!event.currentTarget.contains(event.relatedTarget)) setOpenMenu(null)
        }}
      >
        {menuItems.map(({ key, label, testId }) => {
          const dropdownKey = key === 'session' || key === 'help' ? key : null
          const expanded = dropdownKey !== null && openMenu === dropdownKey
          return (
            <div className="titlebar-menu-entry" id={`titlebar-menu-entry-${key}`} key={key}>
              <button
                className="titlebar-menu-trigger"
                type="button"
                aria-haspopup={dropdownKey ? 'menu' : undefined}
                aria-expanded={dropdownKey ? expanded : undefined}
                aria-controls={dropdownKey ? `titlebar-dropdown-${dropdownKey}` : undefined}
                id={`titlebar-menu-${key}`}
                data-testid={`titlebar-menu-${testId}`}
                onClick={(event) => toggleMenu(key, event)}
                onKeyDown={(event) => handleTriggerKey(event, key)}
              >
                {t(label)}
              </button>
              {expanded && dropdownKey && (
                <div
                  className="titlebar-dropdown"
                  id={`titlebar-dropdown-${dropdownKey}`}
                  data-testid={`titlebar-dropdown-${dropdownKey}`}
                  role="menu"
                  aria-labelledby={`titlebar-menu-${key}`}
                >
                  <ul className="ant-dropdown-menu" role="none" onKeyDown={handleMenuKey}>
                    {dropdownItems[dropdownKey].filter((item) => !(item.id === 'logout' && tokenGate)).map((item) => (
                      <li key={item.id} role="none">
                        <button
                          className="ant-dropdown-menu-item"
                          type="button"
                          role="menuitem"
                          data-testid={item.id === 'logout' ? 'logout' : `titlebar-${dropdownKey}-item-${item.id}`}
                          disabled={(item.id === 'logout' && loggingOut) || (item.id === 'new-local' && creatingLocal)}
                          onClick={(event) => activateItem(dropdownKey, item.id, event)}
                        >
                          {t(item.label)}
                        </button>
                      </li>
                    ))}
                  </ul>
                </div>
              )}
            </div>
          )
        })}
      </nav>

      <button
        className="titlebar-theme-toggle"
        type="button"
        aria-label={theme === 'dark' ? t("切换到浅色主题") : t("切换到深色主题")}
        title={theme === 'dark' ? t("切换到浅色主题") : t("切换到深色主题")}
        data-testid="titlebar-theme-toggle"
        aria-pressed={theme === 'light'}
        onClick={changeTheme}
      >
        {theme === 'dark' ? <IconSun size={16} /> : <IconMoon size={16} />}
      </button>

      <SessionModal
        open={sessionOpen}
        origin={sessionOrigin.origin}
        mode="create"
        onCancel={() => setSessionOpen(false)}
        onSubmit={() => {
          setSessionOpen(false)
          notify(t('会话已创建'))
        }}
      />
      <TelnetModal open={telnetOpen} origin={telnetOrigin.origin} onCancel={() => setTelnetOpen(false)} onSubmit={() => { setTelnetOpen(false); notify(t('会话已创建')) }} />
      <SerialModal open={serialOpen} origin={serialOrigin.origin} onCancel={() => setSerialOpen(false)} onSubmit={() => { setSerialOpen(false); notify(t('会话已创建')) }} />
      <input
        ref={importInputRef}
        type="file"
        accept=".json,.termdeck.json"
        hidden
        disabled={importing}
        data-testid="import-file-input"
        onChange={(event) => {
          const file = event.currentTarget.files?.[0]
          if (file) void importFile(file)
          // Reset metadata selection so selecting the same file again still notifies.
          event.currentTarget.value = ''
        }}
      />
      {importing && <p role="status" data-testid="import-loading">{t("导入中…")}</p>}
      {batchOpen && <BatchCommandPanel onClose={() => setBatchOpen(false)} />}
      <SettingsPanel open={settingsOpen} onClose={() => setSettingsOpen(false)} origin={settingsOrigin.origin} />
      <QuickCommandPanel open={commandsOpen} onClose={() => setCommandsOpen(false)} />
      {advancedPanel?.kind === 'forward' && <PortForwardPanel key={advancedPanel.sessionId} sessionId={advancedPanel.sessionId} onClose={() => setAdvancedPanel(null)} />}
      {advancedPanel?.kind === 'logs' && <SessionLogsPanel key={advancedPanel.sessionId} sessionId={advancedPanel.sessionId} onClose={() => setAdvancedPanel(null)} />}
      <AboutDialog open={infoDialog === 'about'} onClose={() => setInfoDialog(null)} />
      <ShortcutsDialog open={infoDialog === 'shortcuts'} onClose={() => setInfoDialog(null)} />
      <PrivacyDialog open={infoDialog === 'privacy'} onClose={() => setInfoDialog(null)} />
      <FeedbackDialog open={feedbackOpen} onClose={() => setFeedbackOpen(false)} />
      <UpdateDialog open={updateOpen} onClose={() => setUpdateOpen(false)} />
    </header>
  )
}
