// 全局快捷键注册表：同一份定义同时供绑定、设置页与「快捷键说明」使用。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 只用浏览器允许页面拦截的组合键：Ctrl+Tab / Ctrl+W / Ctrl+N 会被浏览器优先处理，
//     标签与新建动作改用 Alt+Shift 组合，不假装能接管浏览器保留键。
//  2. 终端内的普通控制键（Ctrl+C / Ctrl+Z / Ctrl+L 等）必须留给远端 PTY，不在全局层注册。
//  3. 终端的复制粘贴与搜索由 xterm 的按键处理接管，见 terminal/terminalKeys.ts。
export type ShortcutAction =
  | 'commands'
  | 'settings'
  | 'newSession'
  | 'toggleSidebar'
  | 'closeTab'
  | 'nextTab'
  | 'prevTab'
  | 'sftp'
  | 'clear'

export type ShortcutScope = 'global' | 'terminal'

export interface ShortcutSpec {
  /** 展示用的按键组合，例如 `Ctrl + Shift + F` */
  keys: string
  /** 中文说明，同时是设置页与说明对话框的唯一文案来源 */
  description: string
  scope: ShortcutScope
  /** null 表示由浏览器或对话框自身处理，不在本模块绑定 */
  action: ShortcutAction | null
}

export const shortcutSpecs: readonly ShortcutSpec[] = [
  { keys: 'Ctrl + K', description: '打开快捷命令', scope: 'global', action: 'commands' },
  { keys: 'Ctrl + ,', description: '打开设置', scope: 'global', action: 'settings' },
  { keys: 'Alt + Shift + N', description: '新建 SSH 会话', scope: 'global', action: 'newSession' },
  { keys: 'Alt + Shift + B', description: '折叠 / 展开侧栏', scope: 'global', action: 'toggleSidebar' },
  { keys: 'Alt + Shift + W', description: '关闭当前标签', scope: 'global', action: 'closeTab' },
  { keys: 'Alt + Shift + →', description: '切换到下一个标签', scope: 'global', action: 'nextTab' },
  { keys: 'Alt + Shift + ←', description: '切换到上一个标签', scope: 'global', action: 'prevTab' },
  { keys: 'Ctrl + Shift + F', description: '打开当前会话 SFTP', scope: 'global', action: 'sftp' },
  { keys: 'Ctrl + Shift + L', description: '清屏（本地显示，不执行远程命令）', scope: 'global', action: 'clear' },
  { keys: 'Esc', description: '关闭当前浮层', scope: 'global', action: null },
  { keys: 'Ctrl + C', description: '发送中断信号（SIGINT），停止当前进程', scope: 'terminal', action: null },
  { keys: 'Ctrl + L', description: '清屏（发送到远端，等同远端 clear）', scope: 'terminal', action: null },
  { keys: 'Ctrl + Shift + C', description: '复制选中文本', scope: 'terminal', action: null },
  { keys: 'Ctrl + Shift + V', description: '粘贴到终端', scope: 'terminal', action: null },
]

export const shortcutDescriptions = shortcutSpecs.map((spec) => `${spec.keys}：${spec.description}`) as readonly string[]

export interface KeyEventLike {
  key: string
  ctrlKey: boolean
  metaKey: boolean
  altKey: boolean
  shiftKey: boolean
  isComposing?: boolean
  repeat?: boolean
}

/** 把键盘事件映射为动作；未命中返回 null。纯函数，便于单测。 */
export function matchShortcut(event: KeyEventLike): ShortcutAction | null {
  if (event.isComposing || event.repeat) return null
  const key = event.key.length === 1 ? event.key.toLowerCase() : event.key
  const control = event.ctrlKey || event.metaKey
  if (control && !event.altKey) {
    if (!event.shiftKey && key === 'k') return 'commands'
    if (!event.shiftKey && key === ',') return 'settings'
    if (event.shiftKey && key === 'f') return 'sftp'
    if (event.shiftKey && key === 'l') return 'clear'
    return null
  }
  if (event.altKey && !control && event.shiftKey) {
    if (key === 'ArrowRight') return 'nextTab'
    if (key === 'ArrowLeft') return 'prevTab'
    if (key === 'n') return 'newSession'
    if (key === 'b') return 'toggleSidebar'
    if (key === 'w') return 'closeTab'
  }
  return null
}

export type ShortcutHandlers = Partial<Record<ShortcutAction, () => void>>

export function bindShortcuts(
  target: Pick<Document, 'addEventListener' | 'removeEventListener'>,
  actions: ShortcutHandlers,
): () => void {
  const keydown = (event: Event) => {
    const key = event as unknown as KeyboardEvent
    const action = matchShortcut(key)
    const handler = action ? actions[action] : undefined
    if (!action || !handler) return
    key.preventDefault()
    key.stopPropagation()
    handler()
  }
  target.addEventListener('keydown', keydown, { capture: true })
  return () => target.removeEventListener('keydown', keydown, { capture: true })
}
