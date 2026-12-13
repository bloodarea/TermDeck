// 终端双视图切换条：左侧 SSH/SFTP，右侧功能图标。传输入口已移入 SFTP 分页第一行。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 切换视图不负责卸载终端。
import { useT } from '../lib/i18n'
import type { ReactNode } from 'react'
import type { TerminalView } from '../sessions/store'
import '../styles/sftp.css'

interface Props {
  activeView: TerminalView
  onViewChange: (mode: TerminalView) => void
  /** 行最右的六个功能图标（挂在这一行，不是终端内容区浮层） */
  actions?: ReactNode
}

export default function ViewTabs({ activeView, onViewChange, actions }: Props) {
  const t = useT()
  return (
    <div className="view-tabs" data-testid="view-tabs">
      <div className="view-tabs-list" role="tablist" aria-label={t("终端视图")}>
        {(['ssh', 'sftp'] as const).map((view) => (
          <button key={view} type="button" role="tab" aria-selected={activeView === view}
            data-testid={`view-tab-${view}`} className={`view-tab${activeView === view ? ' is-active' : ''}`}
            onClick={() => onViewChange(view)}>{t(view.toUpperCase())}</button>
        ))}
      </div>
      {actions}
    </div>
  )
}
