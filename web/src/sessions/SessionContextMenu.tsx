// 会话右键菜单（编辑 / 连接 / 子窗口打开 / 重命名 / 删除 /
// 刷新 / 导出会话 / 克隆会话 / 颜色 ▸ 七色子菜单）。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//   1. 用 portal 挂 body，避免被侧栏 overflow 裁切。
//   2. 子菜单「颜色」悬停展开，贴主菜单右侧对齐，且不得超出视口。
//   3. 写操作与确认由父组件统一接 API；此处只派发动作，不改菜单结构。
import { useT } from '../lib/i18n'
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import type { SessionSummary } from '../lib/api'
import {
  IconEdit, IconLink, IconWindowOpen, IconRename, IconDelete, IconRefresh,
  IconExportSession, IconCloneSession, IconPalette, IconRight,
} from '../icons'

export const sessionIconColors = {
  primary: 'var(--primary)', success: 'var(--success)', warning: 'var(--warning)',
  danger: 'var(--danger)', secondary: 'var(--text-secondary)', muted: 'var(--text-muted)', white: 'var(--text-primary)',
} as const
export type SessionIconColor = keyof typeof sessionIconColors

/** 子菜单七色，顺序与截图一致：无色 / 黄色 / 蓝色 / 绿色 / 橙色 / 紫色 / 红色 */
const COLOR_ITEMS: Array<{ key: string; label: string; swatch: string }> = [
  { key: 'none', label: '无色', swatch: 'transparent' },
  { key: 'yellow', label: '黄色', swatch: '#fadb14' },
  { key: 'blue', label: '蓝色', swatch: '#1890ff' },
  { key: 'green', label: '绿色', swatch: '#52c41a' },
  { key: 'orange', label: '橙色', swatch: '#fa8c16' },
  { key: 'purple', label: '紫色', swatch: '#722ed1' },
  { key: 'red', label: '红色', swatch: '#f5222d' },
]

interface SessionContextMenuProps {
  session: SessionSummary
  x: number
  y: number
  onEdit: (session: SessionSummary) => void
  onConnect: (session: SessionSummary) => void
  onOpenWindow: (session: SessionSummary) => void
  onRename: (session: SessionSummary) => void
  onDelete: (session: SessionSummary) => void
  onRefresh: (session: SessionSummary) => void
  onExport: (session: SessionSummary) => void
  onClone: (session: SessionSummary) => void
  onColor: (session: SessionSummary, color: string) => void
  onClose: () => void
}

export default function SessionContextMenu({
  session, x, y,
  onEdit, onConnect, onOpenWindow, onRename, onDelete, onRefresh, onExport, onClone, onColor, onClose,
}: SessionContextMenuProps) {
  const t = useT()
  const menu = useRef<HTMLDivElement>(null)
  const firstItem = useRef<HTMLButtonElement>(null)
  const [position, setPosition] = useState({ x, y })

  useLayoutEffect(() => {
    const bounds = menu.current?.getBoundingClientRect()
    if (bounds) {
      setPosition({
        x: Math.max(0, Math.min(x, window.innerWidth - bounds.width)),
        y: Math.max(0, Math.min(y, window.innerHeight - bounds.height)),
      })
    }
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null
    firstItem.current?.focus()
    return () => { if (previous?.isConnected) previous.focus() }
  }, [x, y])

  useEffect(() => {
    const outside = (event: PointerEvent) => {
      if (event.target instanceof Node && !menu.current?.contains(event.target)) onClose()
    }
    // 关闭条件（实测）：仅「点击菜单外部」与「滚动」会关闭；
    // Esc 不关闭，窗口 resize 也不关闭（实测均无效）。
    const dismiss = () => onClose()
    document.addEventListener('pointerdown', outside)
    document.addEventListener('scroll', dismiss, true)
    return () => {
      document.removeEventListener('pointerdown', outside)
      document.removeEventListener('scroll', dismiss, true)
    }
  }, [onClose])

  // 顺序严格对齐截图
  const items = [
    { id: 'edit', label: '编辑', Icon: IconEdit, run: onEdit },
    { id: 'connect', label: '连接', Icon: IconLink, run: onConnect },
    { id: 'window', label: '子窗口打开', Icon: IconWindowOpen, run: onOpenWindow },
    { id: 'rename', label: '重命名', Icon: IconRename, run: onRename },
    { id: 'delete', label: '删除', Icon: IconDelete, run: onDelete },
    { id: 'refresh', label: '刷新', Icon: IconRefresh, run: onRefresh },
    { id: 'export', label: '导出会话', Icon: IconExportSession, run: onExport },
    { id: 'clone', label: '克隆会话', Icon: IconCloneSession, run: onClone },
  ]

  return createPortal(
    <div
      ref={menu}
      className="session-context-scope contextmenu session-menu-panel"
      role="menu"
      aria-label={`${session.name} ${t('会话')}`}
      data-testid="session-context-menu"
      style={{ left: position.x, top: position.y }}
      onContextMenu={(event) => event.preventDefault()}
      // 不用 onBlur 关闭：点击子菜单项/执行脚本后焦点短暂落到 body，
      // 会被误判成"离开菜单"而立刻关掉。关闭只由 pointerdown 外部点击与 Esc 负责。
    >
      <ul>
        {items.map(({ id, label, Icon, run }, index) => (
          <li key={id}>
            <button
              ref={index === 0 ? firstItem : undefined}
              type="button"
              role="menuitem"
              data-testid={`session-menu-${id}`}
              onClick={() => { onClose(); run(session) }}
            >
              <Icon /><span>{t(label)}</span>
            </button>
          </li>
        ))}

        {/* 颜色：二级子菜单。纯 CSS :hover 显示（.color-menu:hover .color-menu-box{display:block}），
            所以这里不做 React 状态控制，子菜单常驻 DOM，由 CSS 决定显隐。 */}
        <li className="session-color-parent">
          <button type="button" role="menuitem" aria-haspopup="menu" data-testid="session-menu-color">
            <IconPalette /><span>{t("颜色")}</span><IconRight className="icon-right" />
          </button>
          <div className="session-color-submenu" role="menu" aria-label={t("会话颜色")} data-testid="session-menu-colors">
            {COLOR_ITEMS.map(({ key, label, swatch }) => (
              <button
                key={key}
                type="button"
                role="menuitem"
                data-testid={`session-menu-color-${key}`}
                onClick={() => { onClose(); onColor(session, key) }}
              >
                <span>{t(label)}</span>
                <span className="session-color-dot" style={{ background: swatch }} aria-hidden="true" />
              </button>
            ))}
          </div>
        </li>
      </ul>
    </div>,
    document.body,
  )
}

export function SessionLogPanel({ session, onClose }: { session: SessionSummary; onClose: () => void }) {
  const t = useT()
  const closeButton = useRef<HTMLButtonElement>(null)
  // 演示用假数据，接后端后替换；不读取终端、不请求真实日志。
  const [logs] = useState(() => [
    'INFO  初始化本地演示会话', 'INFO  读取演示连接配置', 'INFO  正在建立模拟连接…',
    'INFO  模拟身份验证通过', 'INFO  演示终端已就绪', 'DEBUG 收到模拟心跳响应', 'INFO  日志演示结束，未连接后端',
  ].map((line, index) => `[${new Date(Date.now() - (6 - index) * 1000).toLocaleTimeString('zh-CN', { hour12: false })}] ${line}`).join('\n'))
  useEffect(() => {
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null
    closeButton.current?.focus()
    const escape = (event: KeyboardEvent) => { if (event.key === 'Escape') onClose() }
    document.addEventListener('keydown', escape)
    return () => { document.removeEventListener('keydown', escape); if (previous?.isConnected) previous.focus() }
  }, [onClose])
  return createPortal(<div className="session-context-scope session-menu-log-backdrop" onClick={(event) => { if (event.target === event.currentTarget) onClose() }}>
    <section className="session-menu-log-panel" role="dialog" aria-modal="true" aria-labelledby="session-menu-log-title" data-testid="session-log-panel"
      onKeyDown={(event) => { if (event.key === 'Tab') { event.preventDefault(); closeButton.current?.focus() } }}>
      <header className="session-menu-log-header"><h2 id="session-menu-log-title">{session.name} · {t('会话日志')}</h2><button ref={closeButton} type="button" data-testid="session-log-close" aria-label={t("关闭会话日志")} onClick={onClose}>{t("关闭")}</button></header>
      <p className="session-menu-log-notice">{t("演示用假数据 · 非真实连接日志")}</p>
      <pre className="session-menu-log-text">{logs}</pre>
    </section>
  </div>, document.body)
}
