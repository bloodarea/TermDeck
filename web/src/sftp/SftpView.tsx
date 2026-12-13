// SFTP 视图装配：按所属终端会话绑定独立文件/传输状态。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 不以 activeTab 猜测所属会话；只从最近 .terminal-pane 与 workspace 映射解析。
import { useT } from '../lib/i18n'
import { useLayoutEffect, useRef, useState } from 'react'
import type { JSX } from 'react'
import SftpPanel from './SftpPanel'
import type { SftpEntry } from './SftpPane'
import SftpContextMenu from './SftpContextMenu'
import SftpDialogs from './SftpDialogs'
import TransferPanel from './TransferPanel'
import { activateSftpStore, getSessionSftpStore, retainSessionSftpStore, SftpStoreContext } from './sftpStore'
import type { SftpSide, SftpStore } from './sftpStore'
import { useWorkspace } from '../sessions/store'
import { errorMessage } from '../lib/api'
interface MenuState { side: SftpSide; entry: SftpEntry | null; x: number; y: number }
function Contents({ store, active }: { store: SftpStore; active: boolean }) {
  const [menu, setMenu] = useState<MenuState | null>(null)
  const [error, setError] = useState<string | null>(null)
  const localEntries = store((state) => state.localEntries)
  const remoteEntries = store((state) => state.remoteEntries)
  const transferPanelOpen = store((state) => state.transferPanelOpen)
  useLayoutEffect(() => { if (active) activateSftpStore(store) }, [active, store])
  const action = (run: () => void | Promise<void>) => { setError(null); Promise.resolve().then(run).catch((failure) => setError(errorMessage(failure))) }
  return <SftpStoreContext.Provider value={store}>
    {error && <p data-testid="sftp-error" role="alert">{error}</p>}
    <SftpPanel localEntries={localEntries} remoteEntries={remoteEntries} onContextMenu={(event, side, entry) => { event.preventDefault(); setMenu({ side, entry, x: event.clientX, y: event.clientY }) }} />
    {menu && active && <SftpContextMenu side={menu.side} entry={menu.entry} x={menu.x} y={menu.y} onClose={() => setMenu(null)}
      onOpen={(entry) => action(() => entry.type === 'folder' ? store.getState().navigate(menu.side, entry.path) : store.getState().openDialog('edit', menu.side, entry))}
      onRefresh={() => action(() => store.getState().refresh(menu.side))} onError={(failure) => setError(errorMessage(failure))} />}
    {active && <SftpDialogs />}
    {transferPanelOpen && active && <TransferPanel />}
  </SftpStoreContext.Provider>
}
export default function SftpView(): JSX.Element {
  const t = useT()
  const root = useRef<HTMLDivElement>(null)
  const [ownerTab, setOwnerTab] = useState('')
  const sessionId = useWorkspace((state) => state.tabs.find((tab) => tab.id === ownerTab)?.sessionId ?? '')
  const listedSession = useWorkspace((state) => state.sessions.find((item) => item.id === sessionId))
  // Search replaces the sidebar list; keep this mounted pane's known protocol.
  const rememberedSession = useRef(listedSession)
  if (listedSession) rememberedSession.current = listedSession
  const session = listedSession ?? (rememberedSession.current?.id === sessionId ? rememberedSession.current : undefined)
  const supportsSftp = Boolean(session) && (session?.protocol ?? 'ssh') === 'ssh'
  const activeTabId = useWorkspace((state) => state.activeTabId)
  useLayoutEffect(() => {
    const selector = root.current?.closest('.terminal-pane')?.getAttribute('data-testid')
    setOwnerTab(selector?.startsWith('pane-') ? selector.slice(5) : '')
  }, [])
  const store = sessionId && supportsSftp ? getSessionSftpStore(sessionId) : null
  useLayoutEffect(() => {
    if (!store) return
    const release = retainSessionSftpStore(sessionId)
    void store.getState().initialize(sessionId)
    return release
  }, [store, sessionId])
  return <div ref={root} className="sftp-view" data-testid="sftp-view">
    {session && !supportsSftp ? <p role="status" data-testid="sftp-unsupported">{t("该会话不支持 SFTP")}</p> : store ? <Contents key={sessionId} store={store} active={ownerTab === activeTabId} /> : <p role="status">{t("请先选择 SSH 会话")}</p>}
  </div>
}
