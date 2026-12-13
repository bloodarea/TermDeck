// 路由表：登录 → 工作区。HashRouter 便于 Go 单进程托管静态产物时直接刷新。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 骨架期登录不做校验，但口令仍只留在组件内存，禁止持久化。
//  2. Toaster 必须挂在路由之外（全局唯一）：登录页、工作区、最大化页共用一套右上角提醒，
//     否则切路由会把提示丢掉，或出现两个容器叠影。
import { Navigate, Route, Routes } from 'react-router-dom'
import { Toaster } from 'sonner'
import LoginPage from './pages/LoginPage'
import AppShell from './layouts/AppShell'
import FocusView from './pages/FocusView'
import { useTheme } from './lib/theme'

export default function App() {
  const theme = useTheme((state) => state.theme)
  return (
    <>
      {/* 右上角消息提醒：
          - top = 标题栏 40 + 标签栏 36 + 8，让常驻提示不压标签栏右侧的最大化按钮；
          - right = 12，贴着窗口右边（sonner 的 offset 传单值时四边同值，会把提示推到屏幕中间）。 */}
      <Toaster position="top-right" theme={theme} offset={{ top: 84, right: 12 }} gap={8} visibleToasts={4} />
      <Routes>
        <Route path="/login" element={<LoginPage />} />
        <Route path="/workspace" element={<AppShell />} />
        {/* 最大化：独立 Web 标签页，标题为「<会话名> - TermDeck」 */}
        <Route path="/focus/:sessionId" element={<FocusView />} />
        <Route path="*" element={<Navigate to="/workspace" replace />} />
      </Routes>
    </>
  )
}
