// 「子窗口打开」模态框：在应用内以模态形式展示某个会话的终端。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//   1. 这是「应用内模态框」，不是浏览器新窗口 —— 与 TabBar 的全屏按钮（window.open '#/focus/...'）是两回事。
//   2. 动画必须复用全局模态契约：.modal-mask / is-closing / @starting-style，不得自写 keyframes。
//   3. 关闭时延迟卸载，让淡出过渡能播完。
//   4. 模态框尺寸锁定，避免不同会话切换时抖动。
import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import TerminalView from '../terminal/TerminalView'
import '../styles/child-window.css'

interface Props {
  sessionId: string
  title: string
  host?: string
  port?: number
  user?: string
  /** 触发点相对视口中心的偏移，用于「从点击处展开 / 收回」动画 */
  origin?: { x: number; y: number }
  onClose: () => void
}

export default function ChildWindowModal({ sessionId, title, host, port, user, origin, onClose }: Props) {
  const closeRef = useRef<HTMLButtonElement>(null)
  const [closing, setClosing] = useState(false)

  // 关闭：先播淡出，再真正卸载（与全局模态一致）
  const requestClose = () => {
    setClosing(true)
    window.setTimeout(onClose, 160)
  }

  useEffect(() => {
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null
    closeRef.current?.focus()
    const escape = (event: KeyboardEvent) => { if (event.key === 'Escape') requestClose() }
    document.addEventListener('keydown', escape)
    return () => { document.removeEventListener('keydown', escape); if (previous?.isConnected) previous.focus() }
    // requestClose 每次渲染都会重建，但只依赖 onClose 语义不变
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [onClose])

  return createPortal(
    <div
      className={`modal-mask child-window-mask${closing ? ' is-closing' : ''}`}
      data-testid="child-window-mask"
      style={{ '--modal-origin-x': `${origin?.x ?? 0}px`, '--modal-origin-y': `${origin?.y ?? 0}px` } as React.CSSProperties}
      onClick={(event) => { if (event.target === event.currentTarget) requestClose() }}
    >
      <section
        className="modal session-modal child-window"
        role="dialog"
        aria-modal="true"
        aria-labelledby="child-window-title"
        data-testid="child-window"
      >
        <header className="child-window-head">
          <h2 id="child-window-title">{title}</h2>
          <button ref={closeRef} type="button" className="child-window-close" data-testid="child-window-close" aria-label="关闭子窗口" onClick={requestClose}>×</button>
        </header>
        <div className="child-window-body">
          {/* 模态框内是完整的终端面板，和主界面同一套组件 */}
          <TerminalView tabId={`child-${sessionId}`} title={title} sessionId={sessionId} host={host} port={port} user={user} />
        </div>
      </section>
    </div>,
    document.body,
  )
}
