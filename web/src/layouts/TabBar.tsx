// 首页与终端会话标签栏，对应 .top-tab。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：Tab.id 与 sessionId 是不同标识；主视图状态统一放在 store（view），
//      本组件不得再持有本地 view，否则点「首页」只改高亮、正文不跟着切换。
import { IconClose, IconPaneMaximize } from '../icons'
import { useWorkspace } from '../sessions/store'
import '../styles/tabbar.css'

export default function TabBar() {
  const tabs = useWorkspace((state) => state.tabs)
  const activeTabId = useWorkspace((state) => state.activeTabId)
  const view = useWorkspace((state) => state.view)
  const activateTab = useWorkspace((state) => state.activateTab)
  const closeTab = useWorkspace((state) => state.closeTab)
  const showHome = useWorkspace((state) => state.showHome)

  const homeIsActive = view === 'home'
  // 最大化 = 打开一个独立 Web 标签页（浏览器标签页，非应用内 SSH 标签页）
  // 关闭该浏览器标签页即退出最大化，主窗口不受影响。
  const activeTab = tabs.find((t) => t.id === activeTabId)
  const maximizeHref = activeTab ? `#/focus/${encodeURIComponent(activeTab.sessionId)}` : null

  return (
    <div className="top-tab" data-testid="tabbar">
      <button
        className={`home-tab${homeIsActive ? ' home-tab-active' : ''}`}
        type="button"
        aria-current={homeIsActive ? 'page' : undefined}
        data-testid="home-tab"
        onClick={showHome}
      >
        <span>首页</span>
      </button>

      <div className="session-tab" role="tablist" aria-label="终端会话">
        {tabs.map((tab) => {
          const isActive = view === 'terminal' && tab.id === activeTabId
          return (
            <div
              className={`session-tab-item${isActive ? ' session-tab-item-active' : ''}`}
              role="tab"
              aria-selected={isActive}
              tabIndex={isActive ? 0 : -1}
              data-testid={`session-tab-${tab.id}`}
              key={tab.id}
              onClick={() => activateTab(tab.id)}
              onKeyDown={(event) => {
                if (event.target !== event.currentTarget) return
                if (event.key === 'Enter' || event.key === ' ') {
                  event.preventDefault()
                  activateTab(tab.id)
                }
              }}
            >
              <span className="session-name" title={tab.title}>
                {tab.title}
              </span>
              <button
                className="tab-close"
                type="button"
                aria-label={`关闭 ${tab.title}`}
                title={`关闭 ${tab.title}`}
                data-testid={`tab-close-${tab.id}`}
                onClick={(event) => {
                  event.stopPropagation()
                  closeTab(tab.id)
                }}
              >
                <IconClose size={14} />
              </button>
            </div>
          )
        })}
      </div>

      {/* 标签栏行最右只有一个最大化按钮（tiled-btn 18×18）。
          分屏已移入 SSH/SFTP 行的六个功能图标组；这里保留原 testid 的等价入口，
          但视觉上并入图标组，避免同一行出现两组重复的分屏按钮。 */}
      <div className="tab-bar-tool" role="group" aria-label="面板布局">
        <button
          className="tab-bar-tool-button"
          type="button"
          aria-label="在新标签页中最大化"
          title="在新标签页中最大化"
          data-testid="btn-maximize"
          disabled={!maximizeHref}
          onClick={() => {
            if (!maximizeHref) return
            // 新 Web 标签页；页面标题由 FocusView 设为「<会话名> - TermDeck」
            window.open(maximizeHref, '_blank', 'noopener')
          }}
        >
          <IconPaneMaximize size={18} />
        </button>
      </div>
    </div>
  )
}
