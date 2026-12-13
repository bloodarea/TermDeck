// toast.tsx：全站消息提醒的统一出口（基于 sonner），负责右上角通知的文案、生命期与可定位性。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 组件内禁止再自造内联提示条：一律经 tdToast，否则样式、位置与关闭行为会分叉。
//  2. sticky（常驻提示）必须 duration=Infinity 且带显式「关闭」按钮——业务要求「不自动消失，点击才关」。
//  3. 正文与关闭按钮的 data-testid 必须由调用方以**字面量 JSX** 传入（<span data-testid=...> 直接写在标签上），
//     不要在这里用 testId 属性拼：tests/scan-view-slots.cjs 只认标签上的属性字面量，否则契约表会漏项。
//  4. dismissed 只记本页生命周期内的关闭动作，不落 localStorage；跨刷新「只提醒一次」由调用方
//     自己负责（如初始口令提示由引擎实例级标记 + ack 接口保证），本模块不做持久化。
import { toast } from 'sonner'
import type { ReactNode } from 'react'

export type ToastTone = 'success' | 'error' | 'info' | 'warning'

// 各语气的默认停留时长（毫秒）；错误留久一点，避免用户没看清就消失。
const DURATION: Record<ToastTone, number> = { success: 2200, info: 2600, warning: 3200, error: 4600 }

interface CommonOptions {
  id?: string
  description?: ReactNode
  duration?: number
}

const dismissed = new Set<string>()

function show(tone: ToastTone, message: ReactNode, options: CommonOptions = {}) {
  const payload = {
    id: options.id,
    description: options.description,
    duration: options.duration ?? DURATION[tone],
    className: `td-toast td-toast-${tone}`,
    closeButton: false,
  }
  if (tone === 'success') return toast.success(message, payload)
  if (tone === 'error') return toast.error(message, payload)
  if (tone === 'warning') return toast.warning(message, payload)
  return toast.info(message, payload)
}

export interface StickyOptions {
  description?: ReactNode
  /** 关闭按钮内容；调用方负责给它带 data-testid。 */
  dismissLabel: ReactNode
}

// sticky 渲染右上角常驻提示：只有点击「关闭」才会消失（duration=Infinity）。
function sticky(id: string, message: ReactNode, options: StickyOptions) {
  if (dismissed.has(id)) return
  toast(message, {
    id,
    description: options.description,
    duration: Infinity,
    closeButton: false,
    className: 'td-toast td-toast-sticky',
    action: {
      label: options.dismissLabel,
      onClick: () => dismiss(id),
    },
  })
}

// dismiss 关闭并记住，避免同一页面内被再次自动弹回。
function dismiss(id: string) {
  dismissed.add(id)
  toast.dismiss(id)
}

// reset 清掉「已关闭」记忆，供下一次真实事件重新弹出同一 id 的提示（例如再次导入）。
function reset(id: string) {
  dismissed.delete(id)
}

export const tdToast = {
  success: (message: ReactNode, options?: CommonOptions) => show('success', message, options),
  error: (message: ReactNode, options?: CommonOptions) => show('error', message, options),
  info: (message: ReactNode, options?: CommonOptions) => show('info', message, options),
  warning: (message: ReactNode, options?: CommonOptions) => show('warning', message, options),
  sticky,
  dismiss,
  reset,
}
