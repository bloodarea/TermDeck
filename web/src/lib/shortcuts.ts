// 全局快捷键：以活动终端为目标，不向远端发送清屏命令。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 忽略输入法组合/重复按键；清屏复用现有按钮以保持 xterm 所有权。
export const shortcutDescriptions = [
  'Ctrl/Cmd+K：打开快捷命令面板',
  'Ctrl/Cmd+Shift+F：打开当前会话 SFTP',
  'Ctrl/Cmd+Shift+L：清屏（本地显示，不执行远程命令）',
] as const
export function bindShortcuts(target: Pick<Document, 'addEventListener' | 'removeEventListener'>, actions: { commands: () => void; sftp: () => void; clear: () => void }) {
  const keydown = (event: Event) => {
    const key = event as KeyboardEvent
    if (key.isComposing || key.repeat || key.altKey || !(key.ctrlKey || key.metaKey)) return
    const letter = key.key.toLowerCase()
    const action = !key.shiftKey && letter === 'k' ? actions.commands : key.shiftKey && letter === 'f' ? actions.sftp : key.shiftKey && letter === 'l' ? actions.clear : null
    if (action) { key.preventDefault(); key.stopPropagation(); action() }
  }
  target.addEventListener('keydown', keydown, { capture: true })
  return () => target.removeEventListener('keydown', keydown, { capture: true })
}
