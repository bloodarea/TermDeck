// 终端偏好桥接：热更新现有 xterm，并在字体/行高变化后重新适配尺寸。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 订阅必须随视图解绑；不创建终端，不触碰缓冲或重连通道。
import type { ITheme, Terminal } from '@xterm/xterm'
import { usePreferences } from './preferences'
import { useTheme } from './theme'

export const palettes = [
  { name: 'dark', colors: {
    foreground: '#e6e6e6', background: '#121212', cursor: '#4676FF',
    black: '#444444', red: '#ff000f', green: '#8ce10b', yellow: '#ffb900', blue: '#008df8', magenta: '#6d43a6', cyan: '#00d8eb', white: '#ffffff',
    brightBlack: '#444444', brightRed: '#ff2740', brightGreen: '#abe15b', brightYellow: '#ffd242', brightBlue: '#0092ff', brightMagenta: '#9a5feb', brightCyan: '#67fff0', brightWhite: '#ffffff',
  } },
  { name: 'blackEmpire', colors: {
    foreground: '#8ff586', background: '#142838', cursor: '#c4206f',
    black: '#142631', red: '#ff2320', green: '#3ba5ff', yellow: '#e9e75c', blue: '#8ff586', magenta: '#781aa0', cyan: '#8ff586', white: '#ba46b2',
    brightBlack: '#fff688', brightRed: '#d4312e', brightGreen: '#8ff586', brightYellow: '#e9f06d', brightBlue: '#3c7dd2', brightMagenta: '#8230a7', brightCyan: '#6cbc67', brightWhite: '#8ff586',
  } },
  { name: 'light', colors: {
    foreground: '#313131', background: '#FFFFFF', cursor: '#4676FF',
    black: '#444444', red: '#ff000f', green: '#8ce10b', yellow: '#ffb900', blue: '#008df8', magenta: '#6d43a6', cyan: '#00a3b9', white: '#ffffff',
    brightBlack: '#444444', brightRed: '#ff2740', brightGreen: '#abe15b', brightYellow: '#ffd242', brightBlue: '#0092ff', brightMagenta: '#9a5feb', brightCyan: '#58ccbd', brightWhite: '#ffffff',
  } },
  { name: '3024 Day', colors: {
    foreground: '#4a4543', background: '#f7f7f7', cursor: '#4a4543',
    black: '#090300', red: '#db2d20', green: '#01a252', yellow: '#fded02', blue: '#01a0e4', magenta: '#a16a94', cyan: '#b5e4f4', white: '#a5a2a2',
    brightBlack: '#5c5855', brightRed: '#e8bbd0', brightGreen: '#3a3432', brightYellow: '#4a4543', brightBlue: '#807d7c', brightMagenta: '#d6d5d4', brightCyan: '#cdab53', brightWhite: '#f7f7f7',
  } },
] as const

type PreferenceTerminal = Pick<Terminal, 'options' | 'refresh' | 'rows'>
export function applyTerminalPreferences(term: PreferenceTerminal, baseTheme?: ITheme) {
  const preferences = usePreferences.getState().preferences
  const scheme = preferences.colorScheme === 'dark' || preferences.colorScheme === 'light'
    ? useTheme.getState().theme : preferences.colorScheme
  const palette = palettes.find((item) => item.name === scheme)
    ?? palettes.find((item) => item.name === useTheme.getState().theme) ?? palettes[0]
  term.options.fontFamily = preferences.terminalFontFamily === '等宽' ? 'monospace' : `${preferences.terminalFontFamily}, monospace`
  term.options.fontSize = preferences.terminalFontSize
  // xterm rejects lineHeight < 1 even if an older backend accepted it.
  term.options.lineHeight = Math.max(1, preferences.lineHeight)
  term.options.scrollback = preferences.scrollback
  term.options.theme = { ...baseTheme, ...palette.colors, selectionBackground: palette.name === 'light' || palette.name === '3024 Day' ? '#4676ff44' : '#ffffff44' }
  if (term.rows > 0) term.refresh(0, term.rows - 1)
}
export function bindTerminalPreferences(term: PreferenceTerminal, onGeometryChange?: () => void): () => void {
  const apply = () => { applyTerminalPreferences(term); onGeometryChange?.() }
  apply()
  const unsubscribe = usePreferences.subscribe((state, previous) => {
    if (state.preferences !== previous.preferences) apply()
  })
  const unsubscribeTheme = useTheme.subscribe((state, previous) => { if (state.theme !== previous.theme) apply() })
  void usePreferences.getState().load()
  return () => { unsubscribe(); unsubscribeTheme() }
}
