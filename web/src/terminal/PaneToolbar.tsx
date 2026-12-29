// 终端工具栏：拆成两处 —— 最大化在标签栏行最右，六个功能图标在 SSH/SFTP 行最右。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//   1. 不能做成终端内容区里的浮动层；原软件是两个独立行内元素（实测 y=49 与 y=82）。
//   2. 图标 18×18、按钮 28×28、间距 34px（实测相邻图标 x 差）。
//   3. 仅分发面板操作；终端实例、最大化与搜索状态由 TerminalView 保持。
import { useT } from '../lib/i18n'
import {
  IconPaneHierarchy as IconHierarchy,
  IconPaneDownload as IconDownload,
  IconPaneSearch as IconSearch,
  IconPaneCloseTab as IconCloseTab,
  IconPaneSplitVertical as IconSplitVertical,
  IconPaneSplitHorizontal as IconSplitHorizontal,
  IconPaneMaximize as IconMaximize,
  IconTransfer,
} from '../icons'
import type { ReactNode } from 'react'
import '../styles/pane-toolbar.css'

export interface PaneToolbarProps {
  isMaximized: boolean
  isSearchOpen: boolean
  isHierarchyActive: boolean
  onMaximize: () => void
  onHierarchy: () => void
  onDownload: () => void
  onSearch: () => void
  onCloseTab: () => void
  onSplit: (mode: 'vertical' | 'horizontal') => void
  /** 传输任务：计数与开关，图标放在会话层级左侧 */
  transferDone?: number
  transferTotal?: number
  transferOpen?: boolean
  onTransfer?: () => void
  transferPreview?: ReactNode
  /** Text actions prepend to the same right-aligned row; existing icons keep their positions. */
  textActions?: ReactNode
}

/** 标签栏行最右端：只有最大化（实测 18×18，位于标签栏垂直中心）。 */
export function PaneMaximizeButton({ isMaximized, onMaximize }: Pick<PaneToolbarProps, 'isMaximized' | 'onMaximize'>) {
  const t = useT()
  return (
    <button
      type="button"
      className="pane-maximize-button"
      data-testid="pane-toolbar-maximize"
      title={isMaximized ? t("还原") : t("最大化")}
      aria-label={isMaximized ? t("还原") : t("最大化")}
      aria-pressed={isMaximized}
      onClick={onMaximize}
    >
      <IconMaximize size={18} />
    </button>
  )
}

/** SSH/SFTP 行最右端：六个功能图标。 */
export function PaneActionIcons({
  isSearchOpen,
  isHierarchyActive,
  onHierarchy,
  onDownload,
  onSearch,
  onCloseTab,
  onSplit,
  transferDone = 0,
  transferTotal = 0,
  transferOpen = false,
  onTransfer,
  transferPreview,
  textActions,
}: Omit<PaneToolbarProps, 'isMaximized' | 'onMaximize'>) {
  const t = useT()
  return (
    <div className="pane-action-icons" data-testid="pane-toolbar" role="toolbar" aria-label={t("终端面板工具栏")}>
      {textActions}
      {/* 传输任务：单个 SVG 图标 + 计数角标，放在会话层级左侧 */}
      <button type="button" className="pane-action-button pane-action-transfer" data-testid="pane-toolbar-transfer"
        title={t('传输任务：{done} / {total}', { done: transferDone ?? 0, total: transferTotal ?? 0 })}
        aria-label={t('传输任务，已完成 {done}，共 {total} 个', { done: transferDone ?? 0, total: transferTotal ?? 0 })}
        aria-controls="sftp-transfer-panel" aria-expanded={transferOpen}
        onClick={onTransfer}>
        <IconTransfer size={18} />
        {(transferTotal ?? 0) > 0 && (
          <span className="pane-action-badge" data-testid="pane-toolbar-transfer-badge" aria-hidden="true">
            {transferDone} / {transferTotal}
          </span>
        )}
      </button>
      {transferPreview}
      <button type="button" className="pane-action-button" data-testid="pane-toolbar-hierarchy"
        title={t("会话层级")} aria-label={t("会话层级")} aria-pressed={isHierarchyActive} onClick={onHierarchy}>
        <IconHierarchy size={18} />
      </button>
      <button type="button" className="pane-action-button" data-testid="pane-toolbar-download"
        title={t("下载")} aria-label={t("下载")} onClick={onDownload}>
        <IconDownload size={18} />
      </button>
      <button type="button" className="pane-action-button" data-testid="pane-toolbar-search"
        title={t("搜索")} aria-label={t("搜索")} aria-pressed={isSearchOpen} onClick={onSearch}>
        <IconSearch size={18} />
      </button>
      <button type="button" className="pane-action-button" data-testid="pane-toolbar-close-tab"
        title={t("关闭标签")} aria-label={t("关闭标签（会话保留）")} onClick={onCloseTab}>
        <IconCloseTab size={18} />
      </button>
      <button type="button" className="pane-action-button" data-testid="btn-split-vertical"
        title={t("垂直分屏")} aria-label={t("垂直分屏")} onClick={() => onSplit('vertical')}>
        <IconSplitVertical size={18} />
      </button>
      <button type="button" className="pane-action-button" data-testid="btn-split-horizontal"
        title={t("水平分屏")} aria-label={t("水平分屏")} onClick={() => onSplit('horizontal')}>
        <IconSplitHorizontal size={18} />
      </button>
    </div>
  )
}

/** 兼容旧调用：同时渲染两处（仅供独立预览，正常布局请分别挂载上面两个组件）。 */
export default function PaneToolbar(props: PaneToolbarProps) {
  return (
    <>
      <PaneMaximizeButton isMaximized={props.isMaximized} onMaximize={props.onMaximize} />
      <PaneActionIcons {...props} />
    </>
  )
}
