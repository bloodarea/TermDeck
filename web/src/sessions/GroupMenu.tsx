// GroupMenu：会话分组标题「⋯」的下拉菜单（重命名 / 删除分组）。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 用 portal 挂 body 并按触发按钮矩形定位，否则会被侧栏 overflow 裁切。
//  2. 菜单项 testid 保持 `group-rename-<group>` / `group-delete-<group>` 不变，Agent 与契约表依赖它。
//  3. 只派发动作，不发请求：重命名/删除都由父组件统一二次确认后调接口。
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { IconDelete, IconRename } from '../icons'
import { useT } from '../lib/i18n'

export interface GroupMenuProps {
  group: string
  /** 触发按钮左下角坐标（视口坐标）；菜单左边与按钮左边对齐，越界时再夹进视口。 */
  anchor: { x: number; y: number }
  onRename: () => void
  onDelete: () => void
  onClose: () => void
}

const VIEWPORT_GAP = 8

export default function GroupMenu({ group, anchor, onRename, onDelete, onClose }: GroupMenuProps) {
  const t = useT()
  const menu = useRef<HTMLDivElement>(null)
  const firstItem = useRef<HTMLButtonElement>(null)
  const [position, setPosition] = useState({ x: anchor.x, y: anchor.y })

  useLayoutEffect(() => {
    const bounds = menu.current?.getBoundingClientRect()
    if (bounds) {
      setPosition({
        // 对齐触发按钮左边；只有右侧放不下时才向左收，保证菜单永远完整可见。
        x: Math.max(VIEWPORT_GAP, Math.min(anchor.x, window.innerWidth - bounds.width - VIEWPORT_GAP)),
        y: Math.max(VIEWPORT_GAP, Math.min(anchor.y, window.innerHeight - bounds.height - VIEWPORT_GAP)),
      })
    }
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null
    firstItem.current?.focus()
    return () => { if (previous?.isConnected) previous.focus() }
  }, [anchor.x, anchor.y])

  useEffect(() => {
    const outside = (event: PointerEvent) => {
      if (event.target instanceof Node && !menu.current?.contains(event.target)) onClose()
    }
    const escape = (event: KeyboardEvent) => { if (event.key === 'Escape') { event.preventDefault(); onClose() } }
    const dismiss = () => onClose()
    document.addEventListener('pointerdown', outside)
    document.addEventListener('keydown', escape)
    document.addEventListener('scroll', dismiss, true)
    return () => {
      document.removeEventListener('pointerdown', outside)
      document.removeEventListener('keydown', escape)
      document.removeEventListener('scroll', dismiss, true)
    }
  }, [onClose])

  return createPortal(
    <div
      ref={menu}
      className="session-context-scope contextmenu group-menu-panel"
      role="menu"
      aria-label={t('{group} 分组操作', { group })}
      data-testid={`group-menu-panel-${group}`}
      style={{ left: position.x, top: position.y }}
      onContextMenu={(event) => event.preventDefault()}
    >
      <ul>
        <li>
          <button ref={firstItem} type="button" role="menuitem" data-testid={`group-rename-${group}`}
            onClick={() => { onClose(); onRename() }}>
            <IconRename /><span>{t('重命名')}</span>
          </button>
        </li>
        <li>
          <button type="button" role="menuitem" className="is-danger" data-testid={`group-delete-${group}`}
            onClick={() => { onClose(); onDelete() }}>
            <IconDelete /><span>{t('删除分组')}</span>
          </button>
        </li>
      </ul>
    </div>,
    document.body,
  )
}
