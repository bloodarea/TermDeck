// 工作区状态：会话列表、打开的分屏标签、当前激活页。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：标签 id 与 sessionId 不是一回事——同一会话允许开多个终端（后续支持）。
import { create } from 'zustand'
import { api, ApiError, errorMessage, type SessionSummary } from '../lib/api'
import { terminalSocket } from '../lib/terminalSocket'
import type { TerminalPayload, TerminalState } from '../lib/ws'

export interface PendingHostKey {
  tabId: string; sessionId: string; host: string; port: number
  keyType: string; fingerprint: string; changed: boolean
}

type TabSession = Pick<SessionSummary, 'id' | 'name' | 'host' | 'port' | 'user' | 'group' | 'agentAllowed'>

export interface Tab {
  id: string
  sessionId: string
  title: string
  /** 最大化标签页：独占整个终端区（tiled 语义），关闭即退出最大化 */
  maximized?: boolean
}

export type SplitMode = 'none' | 'horizontal' | 'vertical'
export type TerminalView = 'ssh' | 'sftp'
export type ConnectionStatus = 'connected' | 'connecting' | 'disconnected' | 'error'

/** 主视图：首页（快捷入口）或终端区。由标签行为驱动，AppShell 据此渲染正文。 */
export type MainView = 'home' | 'terminal'

interface WorkspaceState {
  sessions: SessionSummary[]
  sessionsLoading: boolean
  sessionsError: string | null
  sessionQuery: string
  refreshSessions: (query?: string) => Promise<void>
  resetWorkspace: () => void
  tabs: Tab[]
  connectionStates: Record<string, ConnectionStatus>
  viewModes: Record<string, TerminalView>
  setViewMode: (tabId: string, mode: TerminalView) => void
  pendingHostKey: PendingHostKey | null
  latencyByTab: Record<string, number>
  setPendingHostKey: (value: PendingHostKey | null) => void
  openChannel: (tabId: string, cols: number, rows: number, sessionId?: string) => void
  retryConnection: (tabId: string) => void
  sendInput: (tabId: string, data: string) => boolean
  resizeChannel: (tabId: string, cols: number, rows: number) => void
  closeChannel: (tabId: string) => void
  activeTabId: string | null
  split: SplitMode
  view: MainView
  selectionMode: boolean
  selectedSessionIds: string[]
  collapsedGroups: string[]
  setSelectionMode: (enabled: boolean) => void
  setSelectedSessionIds: (ids: string[]) => void
  setCollapsedGroups: (groups: string[]) => void
  setSessions: (sessions: SessionSummary[]) => void
  openTab: (session: TabSession) => void
  /** 把指定标签页转成最大化标签页：独占终端区，关闭该标签页即退出最大化 */
  openMaximizedTab: (tabId: string) => void
  closeTab: (tabId: string) => void
  activateTab: (tabId: string) => void
  showHome: () => void
  toggleSplit: (mode: Exclude<SplitMode, 'none'>) => void
}

let tabSeq = 0
// 查询代次保证较慢的旧请求不能覆盖搜索结果或注销后的空状态。
let sessionsRequest = 0

export const useWorkspace = create<WorkspaceState>((set, get) => ({
  sessions: [],
  sessionsLoading: true,
  sessionsError: null,
  sessionQuery: '',
  refreshSessions: async (query) => {
    const q = query ?? get().sessionQuery
    const generation = ++sessionsRequest
    set({ sessionQuery: q, sessionsLoading: true, sessionsError: null })
    try {
      const { sessions } = await api.sessions.list({ q })
      if (generation !== sessionsRequest) return
      get().setSessions(sessions)
      set({ sessionsLoading: false })
    } catch (error) {
      if (generation !== sessionsRequest) throw error
      set({ sessions: [], sessionsLoading: false, sessionsError: errorMessage(error) })
      if (error instanceof ApiError && error.status === 401) get().resetWorkspace()
      throw error
    }
  },
  resetWorkspace: () => {
    ++sessionsRequest
    for (const tab of get().tabs) terminalSocket.close(tab.id)
    terminalSocket.disconnect()
    set({ sessions: [], sessionsLoading: false, sessionsError: null, sessionQuery: '', tabs: [], activeTabId: null, view: 'home', connectionStates: {}, viewModes: {}, latencyByTab: {}, pendingHostKey: null, split: 'none', selectionMode: false, selectedSessionIds: [], collapsedGroups: [] })
  },
  tabs: [],
  connectionStates: {},
  viewModes: {},
  setViewMode: (tabId, mode) => set((state) => ({ viewModes: { ...state.viewModes, [tabId]: mode } })),
  pendingHostKey: null,
  latencyByTab: {},
  setPendingHostKey: (pendingHostKey) => set({ pendingHostKey }),
  openChannel: (tabId, cols, rows, sessionId) => {
    const owner = get().tabs.find((tab) => tab.id === tabId)?.sessionId ?? sessionId
    if (owner) terminalSocket.open(tabId, owner, cols, rows)
  },
  retryConnection: (tabId) => terminalSocket.retry(tabId),
  sendInput: (tabId, data) => terminalSocket.write(tabId, data),
  resizeChannel: (tabId, cols, rows) => terminalSocket.resize(tabId, cols, rows),
  closeChannel: (tabId) => {
    terminalSocket.close(tabId)
    set((state) => {
      const latencyByTab = { ...state.latencyByTab }; delete latencyByTab[tabId]
      return { latencyByTab, pendingHostKey: state.pendingHostKey?.tabId === tabId ? null : state.pendingHostKey }
    })
  },
  activeTabId: null,
  split: 'none',
  view: 'home',

  selectionMode: false,
  selectedSessionIds: [],
  collapsedGroups: [],
  setSelectionMode: (selectionMode) => set({ selectionMode, selectedSessionIds: [] }),
  setSelectedSessionIds: (ids) => set({ selectedSessionIds: [...new Set(ids)] }),
  setCollapsedGroups: (groups) => set({ collapsedGroups: [...new Set(groups)] }),

  setSessions: (sessions) => set((state) => ({
    sessions,
    tabs: state.tabs.map((tab) => { const session = sessions.find((item) => item.id === tab.sessionId); return session ? { ...tab, title: session.name } : tab }),
    selectedSessionIds: state.selectedSessionIds.filter((id) => sessions.some((session) => session.id === id)),
    collapsedGroups: state.collapsedGroups.filter((group) => sessions.some((session) => (session.group || '默认') === group)),
  })),

  openTab: (session) => {
    const existing = get().tabs.find((t) => t.sessionId === session.id)
    if (existing) {
      set({ activeTabId: existing.id, view: 'terminal' })
      return
    }
    tabSeq += 1
    const tab: Tab = { id: `t${tabSeq}`, sessionId: session.id, title: session.name }
    set((state) => ({
      tabs: [...state.tabs, tab],
      activeTabId: tab.id,
      view: 'terminal',
      connectionStates: { ...state.connectionStates, [tab.id]: 'disconnected' },
      viewModes: { ...state.viewModes, [tab.id]: 'ssh' },
    }))
  },

  // 最大化 = 把当前标签页标记为独占，其它标签页不渲染；关闭它即回到普通布局。
  openMaximizedTab: (tabId) => set((state) => {
    if (!state.tabs.some((tab) => tab.id === tabId)) return {}
    return {
      tabs: state.tabs.map((tab) => ({ ...tab, maximized: tab.id === tabId })),
      activeTabId: tabId,
      view: 'terminal',
    }
  }),

  closeTab: (tabId) => {
    get().closeChannel(tabId)
    set((state) => {
      const connectionStates = { ...state.connectionStates }
      delete connectionStates[tabId]
      const tabs = state.tabs.filter((t) => t.id !== tabId)
      const viewModes = { ...state.viewModes }
      delete viewModes[tabId]
      const closedTab = state.tabs.find((tab) => tab.id === tabId)
      if (closedTab && !tabs.some((tab) => tab.sessionId === closedTab.sessionId)) {
        delete viewModes[closedTab.sessionId]
      }
      const closedActive = state.activeTabId === tabId
      const activeTabId = closedActive
        ? tabs.length > 0
          ? tabs[tabs.length - 1].id
          : null
        : state.activeTabId
      return {
        tabs,
        connectionStates,
        viewModes,
        activeTabId,
        split: tabs.length > 1 ? state.split : 'none',
        // 关掉最后一个标签时回到首页，避免正文停留在空终端
        view: activeTabId === null ? 'home' : state.view,
      }
    })
  },

  activateTab: (tabId) => set({ activeTabId: tabId, view: 'terminal' }),

  showHome: () => set({ view: 'home' }),

  toggleSplit: (mode) => set((state) => ({ split: state.split === mode ? 'none' : mode })),
}))

terminalSocket.subscribe((event) => {
  const state = useWorkspace.getState()
  if (event.type === 'latency') {
    useWorkspace.setState({ latencyByTab: { ...state.latencyByTab, [event.tabId]: event.latency } })
    return
  }
  if (event.type === 'disconnected' || event.type === 'connection-failed') {
    const connectionStates = { ...state.connectionStates }
    const latencyByTab = { ...state.latencyByTab }
    for (const id of event.tabIds) { connectionStates[id] = 'disconnected'; delete latencyByTab[id] }
    useWorkspace.setState({ connectionStates, latencyByTab })
    return
  }
  if (event.type !== 'message') return
  const { message } = event
  const tabId = message.channelId!
  const payload = message.payload as TerminalPayload
  if (message.type === 'terminal.state' || message.type === 'terminal.exit' || message.type === 'terminal.close') {
    const status: TerminalState = message.type === 'terminal.state' ? payload.state as TerminalState : 'disconnected'
    const latencyByTab = { ...state.latencyByTab }
    if (status !== 'connected') delete latencyByTab[tabId]
    useWorkspace.setState({ connectionStates: { ...state.connectionStates, [tabId]: status }, latencyByTab })
  }
  // Subscribe here, not only in the mounted pane: hidden tabs can also request trust.
  if (message.type === 'terminal.error' && (payload.code === 'hostkey_unknown' || payload.code === 'hostkey_changed')) {
    const sessionId = state.tabs.find((tab) => tab.id === tabId)?.sessionId ?? message.sessionId
    if (sessionId && typeof payload.host === 'string' && typeof payload.port === 'number' && typeof payload.keyType === 'string' && typeof payload.fingerprint === 'string') {
      state.setPendingHostKey({ tabId, sessionId, host: payload.host, port: payload.port, keyType: payload.keyType, fingerprint: payload.fingerprint, changed: payload.code === 'hostkey_changed' })
    }
  }
})
