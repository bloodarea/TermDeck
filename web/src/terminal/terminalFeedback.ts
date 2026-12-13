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

/**
 * 重连成功的本地分隔行：只进本机屏幕，不回传远端，
 * 用来把「上一次连接留下的失败提示」和本次连接的输出分开。
 */
export function reconnectSeparatorLine(now: Date = new Date()): string {
  const pad = (value: number) => String(value).padStart(2, '0')
  const time = `${pad(now.getHours())}:${pad(now.getMinutes())}:${pad(now.getSeconds())}`
  return `—— ${t('已重新连接 {time}', { time })} ——`
}
