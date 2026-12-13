// 侧栏空白处右键菜单：创建会话类入口 + 刷新 + 导出。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//   1. 只在侧栏空白处触发；会话项与分组标题各有自己的菜单，必须 stopPropagation。
//   2. 关闭条件与其它菜单一致：点击外部或滚动；Esc 不关闭（对齐会话菜单行为）。
//   3. 动画复用全局浮层时长与缓动令牌，不另写数值。
import { useT } from '../lib/i18n'
import { useEffect, useRef } from 'react'
import { createPortal } from 'react-dom'
import { IconDesktop, IconExportSession, IconRefresh, IconSerial, IconTelnet, IconTerminal } from '../icons'
import '../styles/sidebar-blank-menu.css'

export type BlankMenuAction = 'new-ssh' | 'new-telnet' | 'new-serial' | 'new-local' | 'refresh' | 'export-all'

interface Props {
  x: number
  y: number
  onAction: (action: BlankMenuAction) => void
  onClose: () => void
}

const ITEMS: Array<{ id: BlankMenuAction; label: string; Icon: typeof IconDesktop }> = [
  { id: 'new-ssh', label: '创建SSH会话', Icon: IconDesktop },
  { id: 'new-telnet', label: '创建Telnet会话', Icon: IconTelnet },
  { id: 'new-serial', label: '创建串口会话', Icon: IconSerial },
  { id: 'new-local', label: '创建本地会话', Icon: IconTerminal },
  { id: 'refresh', label: '刷新', Icon: IconRefresh },
  { id: 'export-all', label: '导出所有会话', Icon: IconExportSession },
]

export default function SidebarBlankMenu({ x, y, onAction, onClose }: Props) {
  const t = useT()
  const ref = useRef<HTMLDivElement>(null)

  useEffect(() => {
    const outside = (event: PointerEvent) => {
      if (!ref.current?.contains(event.target as Node)) onClose()
    }
    const dismiss = () => onClose()
    document.addEventListener('pointerdown', outside)
    document.addEventListener('scroll', dismiss, true)
    return () => {
      document.removeEventListener('pointerdown', outside)
      document.removeEventListener('scroll', dismiss, true)
    }
  }, [onClose])

  // 贴边翻转：避免菜单超出视口
  const MENU_W = 168
  const MENU_H = ITEMS.length * 32 + 8
  const left = Math.min(x, window.innerWidth - MENU_W - 4)
  const top = Math.min(y, window.innerHeight - MENU_H - 4)

  return createPortal(
    <div
      ref={ref}
      className="sidebar-blank-menu"
      role="menu"
      aria-label={t("侧栏操作")}
      data-testid="sidebar-blank-menu"
      style={{ left, top, width: MENU_W }}
    >
      {ITEMS.map(({ id, label, Icon }) => (
        <button
          key={id}
          type="button"
          role="menuitem"
          data-testid={`sidebar-blank-${id}`}
          onClick={() => { onClose(); onAction(id) }}
        >
          <Icon size={16} />
          <span>{t(label)}</span>
        </button>
      ))}
    </div>,
    document.body,
  )
}
