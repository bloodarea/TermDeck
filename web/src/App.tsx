// 路由表：登录 → 工作区。HashRouter 便于 Go 单进程托管静态产物时直接刷新。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：骨架期登录不做校验，但口令仍只留在组件内存，禁止持久化。
import { Navigate, Route, Routes } from 'react-router-dom'
import LoginPage from './pages/LoginPage'
import AppShell from './layouts/AppShell'
import FocusView from './pages/FocusView'

export default function App() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route path="/workspace" element={<AppShell />} />
      {/* 最大化：独立 Web 标签页，标题为「<会话名> - TermDeck」 */}
      <Route path="/focus/:sessionId" element={<FocusView />} />
      <Route path="*" element={<Navigate to="/workspace" replace />} />
    </Routes>
  )
}
