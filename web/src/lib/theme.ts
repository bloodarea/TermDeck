// 主题状态：明/暗两套，持久化到 localStorage，并同步 <html data-theme>。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 主题值必须写到 <html> 的 data-theme 上，CSS 变量与 logo 切换都依赖它。
//  2. 这里只存主题偏好，禁止存任何凭据。
//  3. 主题是「本机偏好」，服务端 /api/preferences 里的 theme 只是记录：读取偏好时绝不能拿它改界面，
//     否则一打开「设置」（会重新拉偏好）就会把用户刚选的主题改回服务端旧值。
import { create } from 'zustand'

export type Theme = 'dark' | 'light'

const STORAGE_KEY = 'termdeck.theme'

function readInitial(): Theme {
  try {
    const saved = localStorage.getItem(STORAGE_KEY)
    if (saved === 'dark' || saved === 'light') return saved
  } catch {
    // localStorage 不可用时退回默认值，不抛错
  }
  return 'dark'
}

function apply(theme: Theme) {
  document.documentElement.dataset.theme = theme
  // favicon 与页面 logo 使用同一交叉映射：深色主题用白底版，浅色主题用深底版
  const faviconTheme = theme === 'dark' ? 'light' : 'dark'
  const link = document.getElementById('app-favicon')
  if (link) link.setAttribute('href', `/favicon-${faviconTheme}.png`)
  try {
    localStorage.setItem(STORAGE_KEY, theme)
  } catch {
    // 忽略写入失败
  }
}

interface ThemeState {
  theme: Theme
  setTheme: (theme: Theme) => void
  toggle: () => void
}

const initial = readInitial()
apply(initial)

export const useTheme = create<ThemeState>((set, get) => ({
  theme: initial,
  setTheme: (theme) => {
    apply(theme)
    set({ theme })
  },
  toggle: () => {
    const next: Theme = get().theme === 'dark' ? 'light' : 'dark'
    apply(next)
    set({ theme: next })
  },
}))
