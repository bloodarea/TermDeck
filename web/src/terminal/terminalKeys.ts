// 终端内按键接管：只截获浏览器/终端两头都需要、且不会与远端 readline 冲突的组合。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. Ctrl+C / Ctrl+Z / Ctrl+L / Ctrl+F 等普通控制键必须原样发给远端 PTY，不能在这里吞掉。
//  2. 只接管 Ctrl/Cmd+Shift+C 与 Ctrl/Cmd+Shift+V；返回 false 表示不让 xterm 再发字节。
export interface TerminalKeyEventLike {
  type: string
  key: string
  ctrlKey: boolean
  metaKey: boolean
  altKey: boolean
  shiftKey: boolean
  isComposing?: boolean
}

export type TerminalKeyAction = 'copy' | 'paste'

export function matchTerminalKey(event: TerminalKeyEventLike): TerminalKeyAction | null {
  if (event.type !== 'keydown' || event.isComposing || event.altKey) return null
  const control = event.ctrlKey || event.metaKey
  if (!control || !event.shiftKey) return null
  const key = event.key.length === 1 ? event.key.toLowerCase() : event.key
  if (key === 'c') return 'copy'
  if (key === 'v') return 'paste'
  return null
}
