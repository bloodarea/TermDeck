// 模态框 origin-aware 动画：记录触发元素位置，把「从点击处向中央展开」的位移注入 CSS 变量。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 必须在模态框打开前捕获坐标（点击事件里同步读），打开后再读会拿到已移动的布局。
//  2. 位移量按视口中心与触发点之差计算，配合 scale 形成「由小到大 + 由点到面」的复合动画。
//  3. 关闭时反向播放：读取同一组变量即可，无需重新测量。
import { useCallback, useRef, useState } from 'react'

export interface ModalOrigin {
  /** 触发点相对视口中心的水平偏移（px），正值表示触发点在中心右侧 */
  x: number
  /** 触发点相对视口中心的垂直偏移（px） */
  y: number
}

const CENTERED: ModalOrigin = { x: 0, y: 0 }

/**
 * 捕获模态框触发位置。
 * 用法：
 *   const { origin, capture, reset } = useModalOrigin()
 *   <button onClick={(e) => { capture(e); setOpen(true) }} />
 *   <SessionModal origin={origin} ... />
 */
export function useModalOrigin() {
  const [origin, setOrigin] = useState<ModalOrigin>(CENTERED)
  const lastRef = useRef<ModalOrigin>(CENTERED)

  const capture = useCallback((event: { currentTarget?: Element | null; clientX?: number; clientY?: number }) => {
    let cx = event.clientX
    let cy = event.clientY
    // 键盘触发时没有 clientX/Y，退化为元素中心
    if (cx === undefined || cy === undefined || (cx === 0 && cy === 0)) {
      const el = event.currentTarget as Element | null
      if (el) {
        const rect = el.getBoundingClientRect()
        cx = rect.left + rect.width / 2
        cy = rect.top + rect.height / 2
      }
    }
    if (cx === undefined || cy === undefined) {
      setOrigin(CENTERED)
      lastRef.current = CENTERED
      return
    }
    const next: ModalOrigin = {
      x: Math.round(cx - window.innerWidth / 2),
      y: Math.round(cy - window.innerHeight / 2),
    }
    lastRef.current = next
    setOrigin(next)
  }, [])

  const reset = useCallback(() => {
    setOrigin(CENTERED)
    lastRef.current = CENTERED
  }, [])

  return { origin, lastOrigin: lastRef, capture, reset }
}

/** 把 origin 转成内联 CSS 变量，供 modal.css 的起始态使用。 */
export function originStyle(origin: ModalOrigin): React.CSSProperties {
  return {
    '--modal-origin-x': `${origin.x}px`,
    '--modal-origin-y': `${origin.y}px`,
  } as React.CSSProperties
}
