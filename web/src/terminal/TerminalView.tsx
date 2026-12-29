// 终端双视图：保活 xterm，切换 SSH/SFTP 外壳并共享底部连接状态。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// ResizeObserver + FitAddon 跟随容器；隐藏标签只 detach，关闭标签才 dispose。
// 输入不缓存；剪贴板失败提示权限原因，主题切换不重建终端。
// data-term-* 只写容器 DOM 属性（滚动位置/缓冲区行数/连接代次），不进 React 状态。
import { useT } from '../lib/i18n'
import { tdToast } from '../lib/toast'
import { useEffect, useRef, useState } from 'react'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { bindTerminalPreferences } from '../lib/terminalPrefs'
import { usePreferences } from '../lib/preferences'
import { useWorkspace } from '../sessions/store'
import { terminalSocket } from '../lib/terminalSocket'
import type { TerminalPayload } from '../lib/ws'
import { clearTerminalInput, reconnectSeparatorLine, showConnectionFailure } from './terminalFeedback'
import { bindTerminalStateAttrs } from './terminalStateAttrs'
import { matchTerminalKey } from './terminalKeys'
import StatusBar from './StatusBar'
import { getSessionSftpStore } from '../sftp/sftpStore'
import ViewTabs from './ViewTabs'
import { PaneActionIcons } from './PaneToolbar'
import ServerInfoPanel from './ServerInfoPanel'
import { IconClose, IconCopy, IconPaneClear } from '../icons'
import SftpView from '../sftp/SftpView'
import SftpStatusBar from '../sftp/SftpStatusBar'
import TransferQueuePreview from '../sftp/TransferQueuePreview'

interface Props {
  title: string
  sessionId: string
  tabId?: string
  host?: string
  port?: number
  user?: string
}

/** 从 CSS 变量读取终端配色，保证与当前主题一致。 */
function readTerminalColors() {
  const cs = getComputedStyle(document.documentElement)
  const get = (name: string, fallback: string) => cs.getPropertyValue(name).trim() || fallback
  return {
    background: get('--terminal-bg', '#101216'),
    foreground: get('--terminal-fg', '#e6e9ef'),
    cursor: get('--terminal-cursor', '#4c8dff'),
    // 浅色主题下白底黑字，选区必须有可见底色，否则白底上看不见
    selectionBackground: get('--terminal-selection', 'rgba(255, 255, 255, 0.3)'),
  }
}

// AppShell mounts only visible panes. Keep the live xterm DOM and subscriptions by tab,
// detach on view unmount, dispose only when that workspace tab really closes.
interface CachedTerminal {
  term: Terminal
  fit: FitAddon
  element: HTMLDivElement
  unsubscribe: () => void
  /** 重挂载时刷新 data-term-*，保证属性与当前缓冲区一致 */
  syncState: () => void
}
const terminals = new Map<string, CachedTerminal>()
// 长生命周期的 xterm 回调在创建时绑定；重挂载后必须从这张表取「当前实例」的动作，
// 否则会调用已卸载实例上已置空的 termRef，表现为复制/粘贴无反应。
const paneActions = new Map<string, { focus: () => void; clipboard: (mode: 'copy' | 'paste') => void }>()
useWorkspace.subscribe((state, previous) => {
  for (const tab of previous.tabs) {
    if (state.tabs.some((current) => current.id === tab.id)) continue
    const cached = terminals.get(tab.id)
    if (cached) { cached.unsubscribe(); cached.term.dispose(); terminals.delete(tab.id); paneActions.delete(tab.id) }
  }
})

export default function TerminalView({ title, sessionId, tabId, host, port, user }: Props) {
  const t = useT()
  // 兼容旧调用方；视图状态缺省使用 sessionId，连接状态仍映射到实际标签。
  const viewTabId = tabId ?? sessionId
  const activeView = useWorkspace((state) => state.viewModes[viewTabId] ?? 'ssh')
  const setViewMode = useWorkspace((state) => state.setViewMode)
  const closeTab = useWorkspace((state) => state.closeTab)
  const toggleSplit = useWorkspace((state) => state.toggleSplit)
  const [isSearchOpen, setIsSearchOpen] = useState(false)
  const searchPosition = useRef(-1)
  const identityRef = useRef({ tabId: '', sessionId: '' })
  // 传输入口和计数按当前 SSH 会话绑定，不随面板切换或标签重挂丢失。
  const sftpStore = getSessionSftpStore(sessionId)
  const transferPanelOpen = sftpStore((state) => state.transferPanelOpen)
  const transfers = sftpStore((state) => state.transfers)
  const [serverInfoOpen, setServerInfoOpen] = useState(false)
  const rightClickPaste = usePreferences((state) => state.preferences.rightClickPaste)
  // 侧栏状态目前仅存在于 AppShell 内；此处按契约保留可访问的本地视觉反馈。
  const [isHierarchyActive, setIsHierarchyActive] = useState(false)
  const resolvedTabId = useWorkspace((state) => tabId
    ?? state.tabs.find((tab) => tab.sessionId === sessionId && tab.id === state.activeTabId)?.id
    ?? state.tabs.find((tab) => tab.sessionId === sessionId)?.id
    ?? sessionId)
  const hostRef = useRef<HTMLDivElement>(null)
  const termRef = useRef<Terminal | null>(null)
  identityRef.current = { tabId: resolvedTabId, sessionId }
  const searchOpenRef = useRef(isSearchOpen)
  searchOpenRef.current = isSearchOpen
  const openTransferQueue = () => {
    sftpStore.setState({ transferPreviewOpen: false, transferPanelOpen: true })
    if (activeView !== 'sftp') setViewMode(viewTabId, 'sftp')
  }
  const toggleTransferQueue = () => {
    if (activeView !== 'sftp') {
      setViewMode(viewTabId, 'sftp')
      sftpStore.setState({ transferPanelOpen: true })
    } else sftpStore.getState().toggleTransferPanel()
  }

  // 自动聚焦只在「安全时机」发生：面板可见、当前标签、没有搜框/对话框/其它输入框占着焦点。
  // 浏览器里按键只发给拥有焦点的元素；不补这一步，从侧栏点开会话后 Ctrl+C 会被浏览器当复制吞掉。
  const focusTerminal = () => {
    const term = termRef.current, host = hostRef.current
    if (!term || !host || host.clientWidth === 0) return
    if (searchOpenRef.current) return
    if (resolvedTabId !== useWorkspace.getState().activeTabId) return
    const active = document.activeElement as HTMLElement | null
    if (active && (active.closest('[role="dialog"]') || active.closest('[data-testid="settings-panel"]'))) return
    if (active && (active instanceof HTMLInputElement || active instanceof HTMLTextAreaElement || active instanceof HTMLSelectElement || active.isContentEditable)) return
    term.focus()
  }

  const clipboard = async (mode: 'copy' | 'paste') => {
    const term = termRef.current
    if (!term) return
    try {
      if (!navigator.clipboard) throw new Error(t('当前页面不支持剪贴板，请使用 HTTPS 或 localhost'))
      if (mode === 'copy') {
        if (!term.hasSelection()) { tdToast.warning(<span data-testid="terminal-notice">{t("请先选中要复制的终端文本")}</span>, { id: 'terminal-notice' }); return }
        await navigator.clipboard.writeText(term.getSelection())
      } else {
        const text = await navigator.clipboard.readText()
        // xterm paste honors bracketed-paste mode and feeds onData.
        if (useWorkspace.getState().connectionStates[resolvedTabId] !== 'connected') throw new Error(t('终端未连接，未发送粘贴内容'))
        term.paste(text)
      }
      tdToast.success(<span data-testid="terminal-notice">{mode === 'copy' ? t("已复制选中文本") : t("已粘贴到终端")}</span>, { id: 'terminal-notice' })
      term.focus()
    } catch (error) { tdToast.error(<span data-testid="terminal-notice">{t('剪贴板操作失败：{error}', { error: error instanceof Error ? error.message : t('请检查浏览器剪贴板权限') })}</span>, { id: 'terminal-notice' }) }
  }

  useEffect(() => {
    const host = hostRef.current
    if (!host) return

    const { tabId: channelId, sessionId: owner } = identityRef.current
    let cached = terminals.get(channelId)
    if (!cached) {
      const term = new Terminal({
        fontFamily: 'Consolas, "Cascadia Mono", monospace',
        fontSize: 13,
        cursorBlink: true,
        disableStdin: true,
        theme: readTerminalColors(),
      })
      const fit = new FitAddon()
      term.loadAddon(fit)
      const element = document.createElement('div')
      element.style.width = '100%'; element.style.height = '100%'
      host.appendChild(element)
      term.open(element)
      term.attachCustomKeyEventHandler((event) => {
        const action = matchTerminalKey(event)
        if (!action) return true
        event.preventDefault()
        paneActions.get(channelId)?.clipboard(action)
        return false
      })
      const textarea = term.textarea
      const markFocused = () => { element.dataset.termFocused = 'true' }
      const clearFocused = () => { delete element.dataset.termFocused }
      textarea?.addEventListener('focus', markFocused)
      textarea?.addEventListener('blur', clearFocused)
      // 连接代次：首个连接为 1；断开或失败后重新连上 +1，并补一行本地分隔线，
      // 让「上一次连接留下的提示」与本次输出在屏幕上可区分。
      const connection = { generation: 1, connected: false, established: false, failed: false }
      const stateAttrs = bindTerminalStateAttrs(term, element, () => connection.generation)
      const input = term.onData((data) => { useWorkspace.getState().sendInput(channelId, data) })
      const unsubscribe = terminalSocket.subscribe((event) => {
        if (event.type === 'connection-failed' && event.tabIds.includes(channelId)) {
          connection.connected = false; connection.failed = true
          showConnectionFailure(term, { message: event.message })
          return
        }
        if (event.type === 'disconnected' && event.tabIds.includes(channelId)) {
          connection.connected = false
          term.options.disableStdin = true
          clearTerminalInput(term)
          return
        }
        if (event.type !== 'message' || event.message.channelId !== channelId) return
        const payload = event.message.payload as TerminalPayload
        // input_busy 只表示本次击键被另一个客户端占用：只弹提示，不写终端内容、不动 stdin。
        if (event.message.type === 'terminal.input_busy') {
          tdToast.info(<span data-testid="terminal-input-busy">{t('当前终端正在输入，请稍后重试')}</span>, { id: 'terminal-input-busy' })
          return
        }
        if (event.message.type === 'terminal.data' && event.data) term.write(event.data)
        if (event.message.type === 'terminal.state') {
          const connected = payload.state === 'connected'
          if (connected && !connection.connected && (connection.established || connection.failed)) {
            connection.generation += 1
            term.writeln(`\x1b[0m\r\n${reconnectSeparatorLine()}`)
            stateAttrs.sync()
          }
          if (connected) { connection.established = true; connection.failed = false }
          connection.connected = connected
          term.options.disableStdin = !connected
          clearTerminalInput(term)
          if (connected) requestAnimationFrame(() => { if (element.isConnected) paneActions.get(channelId)?.focus() })
        }
        if (event.message.type === 'terminal.exit') {
          connection.connected = false
          term.options.disableStdin = true
          clearTerminalInput(term)
          term.writeln(`\r\n[${t('终端已退出：{code}，{reason}', { code: String(payload.code ?? ''), reason: String(payload.reason ?? '') })}]`)
        }
        if (event.message.type === 'terminal.error') {
          connection.connected = false; connection.failed = true
          showConnectionFailure(term, payload)
        }
      })
      cached = {
        term, fit, element,
        unsubscribe: () => {
          input.dispose(); stateAttrs.dispose(); unsubscribe()
          textarea?.removeEventListener('focus', markFocused)
          textarea?.removeEventListener('blur', clearFocused)
          delete element.dataset.termFocused
        },
        syncState: stateAttrs.sync,
      }
      terminals.set(channelId, cached)
    } else {
      host.appendChild(cached.element)
      // 重新挂载的终端沿用旧缓冲区，属性按当前状态重算一次。
      cached.syncState()
    }
    const { term, fit } = cached
    termRef.current = term
    const fitVisible = () => {
      if (host.clientWidth > 0 && host.clientHeight > 0) {
        fit.fit()
        useWorkspace.getState().resizeChannel(channelId, term.cols, term.rows)
      }
    }
    const unbindPreferences = bindTerminalPreferences(term, fitVisible)
    fitVisible()
    useWorkspace.getState().openChannel(channelId, term.cols, term.rows, owner)
    const paneEntry = { focus: focusTerminal, clipboard: (mode: 'copy' | 'paste') => void clipboard(mode) }
    paneActions.set(channelId, paneEntry)
    // 标签切换与首次打开：等一帧让布局稳定后再抢焦点，避免焦点留在侧栏按钮上。
    const focusFrame = requestAnimationFrame(() => { if (host.isConnected) focusTerminal() })
    let resizeTimer: ReturnType<typeof setTimeout> | undefined
    const observer = new ResizeObserver(() => {
      clearTimeout(resizeTimer)
      resizeTimer = setTimeout(fitVisible, 60)
    })
    observer.observe(host)

    return () => {
      observer.disconnect()
      unbindPreferences()
      if (paneActions.get(channelId) === paneEntry) paneActions.delete(channelId)
      cancelAnimationFrame(focusFrame)
      clearTimeout(resizeTimer)
      cached.element.remove()
      termRef.current = null
      // Focus route has no workspace tab; it must release its channel on unmount.
      if (!useWorkspace.getState().tabs.some((tab) => tab.id === channelId) && terminals.get(channelId) === cached) {
        useWorkspace.getState().closeChannel(channelId)
        cached.unsubscribe(); term.dispose(); terminals.delete(channelId)
      }
    }
  }, [title, sessionId])

  // 从 SFTP 切回 SSH 时，焦点通常停在视图标签按钮上，需要重新交给终端。
  useEffect(() => {
    if (activeView !== 'ssh') return
    const timer = setTimeout(() => { if (hostRef.current?.isConnected) focusTerminal() }, 0)
    return () => clearTimeout(timer)
  }, [activeView])

  // bindTerminalPreferences owns theme + preference subscriptions while mounted;
  // custom palettes win and the default palette still follows light/dark switches.

  // addon-search is not installed: search visible buffer lines, select and scroll.
  const search = (query: string, next = false) => {
    const term = termRef.current
    if (!term || !query) { searchPosition.current = -1; term?.clearSelection(); return }
    const buffer = term.buffer.active
    const start = next ? searchPosition.current + 1 : 0
    for (let offset = 0; offset < buffer.length; offset++) {
      const line = (start + offset) % buffer.length
      const column = buffer.getLine(line)?.translateToString(true).indexOf(query) ?? -1
      if (column >= 0) {
        searchPosition.current = line
        term.select(column, line, query.length)
        term.scrollToLine(line)
        tdToast.dismiss('terminal-notice')
        return
      }
    }
    tdToast.info(<span data-testid="terminal-notice">{t("未找到匹配内容")}</span>, { id: 'terminal-notice' })
  }
  // SSH 客户端习惯：终端区域右键直接粘贴。偏好关闭时交还浏览器默认菜单。
  const onTerminalContextMenu = (event: React.MouseEvent<HTMLDivElement>) => {
    if (!rightClickPaste) return
    event.preventDefault()
    void clipboard('paste')
  }

  return (
    <div className="terminal-pane-inner">
      <ViewTabs
        activeView={activeView}
        onViewChange={(mode) => setViewMode(viewTabId, mode)}
        actions={
          <PaneActionIcons
            isSearchOpen={isSearchOpen}
            isHierarchyActive={isHierarchyActive}
            onHierarchy={() => setIsHierarchyActive((value) => !value)}
            onDownload={() => setViewMode(viewTabId, 'sftp')}
            onSearch={() => setIsSearchOpen((value) => !value)}
      onCloseTab={() => closeTab(resolvedTabId)}
            onSplit={toggleSplit}
            transferDone={transfers.filter((t) => t.status === 'done').length}
            transferTotal={transfers.length}
            transferOpen={transferPanelOpen}
            onTransfer={toggleTransferQueue}
            transferPreview={<TransferQueuePreview store={sftpStore} onOpenQueue={openTransferQueue} />}
            textActions={
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }} aria-label={t("终端文本操作")} data-testid="terminal-text-actions">
                <button type="button" className="pane-action-button" data-testid="terminal-copy" title={t("复制选中文本")} aria-label={t("复制选中文本")} onClick={() => void clipboard('copy')}>
                  <IconCopy size={18} />
                </button>
                <button type="button" className="pane-action-button" data-testid="terminal-paste" title={t("粘贴到终端")} aria-label={t("粘贴到终端")} onClick={() => void clipboard('paste')}>
                  <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="M9 5H6a2 2 0 0 0-2 2v13h16V7a2 2 0 0 0-2-2h-3" /><rect x="9" y="3" width="6" height="4" rx="1" /><path d="M8 12h8M8 16h6" />
                  </svg>
                </button>
                <button type="button" className="pane-action-button" data-testid="terminal-clear" title={t("清屏（仅本地显示）")} aria-label={t("清屏（仅本地显示）")} onClick={() => { termRef.current?.clear(); termRef.current?.focus() }}>
                  <IconPaneClear size={18} />
                </button>
              </span>
            }
          />
        }
      />
      {isSearchOpen && (
        <div className="pane-toolbar-search-bar" data-testid="pane-toolbar-search-bar" role="search" aria-label={t("终端搜索")}>
          <input
            type="search"
            data-testid="pane-toolbar-search-input"
            aria-label={t("搜索终端内容")}
            placeholder={t("搜索终端内容")}
            autoFocus
            onChange={(event) => search(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === 'Enter') { event.preventDefault(); search(event.currentTarget.value, true) }
              if (event.key === 'Escape') {
                setIsSearchOpen(false)
                termRef.current?.focus()
              }
            }}
          />
          <button
            type="button"
            data-testid="pane-toolbar-search-close"
            title={t("关闭搜索")}
            aria-label={t("关闭搜索")}
            onClick={() => {
              setIsSearchOpen(false)
              termRef.current?.focus()
            }}
          >
            <IconClose size={16} />
          </button>
        </div>
      )}
      <div className="terminal-view-wrap">
        <div className="terminal-view-content" data-testid="ssh-view" hidden={activeView !== 'ssh'} onContextMenu={onTerminalContextMenu}>
          <div className="terminal-host" data-testid="terminal-host" ref={hostRef} />
        </div>
        <div className="terminal-view-content" data-testid="sftp-view" hidden={activeView !== 'sftp'}>
          <SftpView tabId={resolvedTabId} />
        </div>
      </div>
      {/* 侧栏覆盖在终端之上，用「整块从右侧滑入」制造推拉的观感，终端不重排 */}
      <ServerInfoPanel open={serverInfoOpen} onClose={() => setServerInfoOpen(false)} host={host} port={port} user={user} />
      {activeView === 'sftp' ? <SftpStatusBar sessionId={sessionId} /> :
        <StatusBar tabId={resolvedTabId} title={title} host={host} port={port} user={user}
          serverInfoOpen={serverInfoOpen} onToggleServerInfo={() => setServerInfoOpen((v) => !v)} />}
    </div>
  )
}
