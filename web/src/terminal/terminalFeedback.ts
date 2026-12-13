// 终端失败提示：只接收错误字段，不读取或拼接用户输入。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 单独起行、复位终端模式并清空隐藏 textarea，防止旧输入混入提示。
import { t } from '../lib/i18n'

interface FeedbackTerminal {
  options: { disableStdin?: boolean }
  textarea?: HTMLTextAreaElement
  writeln: (text: string) => void
}
export function connectionFailureLine(payload: { code?: unknown; message?: unknown }): string {
  const reason = typeof payload.message === 'string' && payload.message.trim()
    ? payload.message : typeof payload.code === 'string' ? payload.code : t('终端连接失败，请重试')
  return `[${t('连接失败')}] ${reason.replace(/[\u0000-\u001f\u007f-\u009f]/g, ' ')}`
}
export function clearTerminalInput(term: FeedbackTerminal) {
  if (term.textarea) term.textarea.value = ''
}
export function showConnectionFailure(term: FeedbackTerminal, payload: { code?: unknown; message?: unknown }) {
  term.options.disableStdin = true
  clearTerminalInput(term)
  // Reset attributes, move to a fresh line and erase it before writing diagnostic text.
  term.writeln(`\x1b[0m\r\n\x1b[2K${connectionFailureLine(payload)}`)
}
