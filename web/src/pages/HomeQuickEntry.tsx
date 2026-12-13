// 首页快捷入口：品牌区（用户设计稿 Logo）+ 创建入口 + 底部空占位。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. Logo 走 <Logo> 组件按主题切换，不得引用原产品图片。
//  2. 凭证仅由 SessionModal 的组件状态承载。
//  3. 「创建本地终端」不弹窗——直接开终端（见 docs/internal/research/ 下的会话弹窗实测 §4）。
import { useState } from 'react'
import type { JSX } from 'react'
import type { SessionSummary } from '../lib/api'
import SessionModal from '../sessions/SessionModal'
import Logo from '../components/Logo'
import { useWorkspace } from '../sessions/store'
import { tdToast } from '../lib/toast'
import '../styles/home.css'

export interface HomeQuickEntryProps {
  sessions: SessionSummary[]
}

export default function HomeQuickEntry(_props: HomeQuickEntryProps): JSX.Element {
  const [modalOpen, setModalOpen] = useState(false)
  const openTab = useWorkspace((s) => s.openTab)

  return (
    <main className="quick-entry" data-testid="home-quick-entry">
      <div className="header-container">
        <header className="header" data-testid="home-brand">
          <Logo size={66} source={256} className="home-logo" alt="TermDeck" testId="home-logo" />
          <div className="home-brand-text">
            <span className="home-brand-name">TermDeck</span>
            <span className="home-brand-tagline">简单·安全·稳定</span>
          </div>
        </header>
      </div>

      <section className="opration" aria-label="快捷入口">
        <button
          className="home-action local"
          type="button"
          data-testid="home-action-ssh"
          onClick={() => setModalOpen(true)}
        >
          创建SSH会话
        </button>
        <button
          className="home-action ssh"
          type="button"
          data-testid="home-action-local"
          onClick={() => {
            // 无弹窗：直接创建本地终端并入标签
            openTab({
              id: `local-${Date.now()}`,
              name: '本地终端',
              host: 'localhost',
              port: 0,
              user: 'local',
              group: '默认',
              agentAllowed: true,
            })
          }}
        >
          创建本地终端
        </button>
      </section>

      <SessionModal
        open={modalOpen}
        mode="create"
        onCancel={() => setModalOpen(false)}
        onSubmit={() => { setModalOpen(false); tdToast.success(<span data-testid="home-local-toast">会话已保存</span>, { id: 'home-local-toast' }) }}
      />
    </main>
  )
}
