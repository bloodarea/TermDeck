// 最大化视图：由 window.open 打开的独立 Web 标签页，只渲染单个会话的终端。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//   1. 这是浏览器标签页，不是应用内的 SSH 会话标签页；页面标题为「<会话名> - TermDeck」。
//   2. 关闭该浏览器标签页即退出最大化，主窗口状态不受影响。
//   3. 不得在这里做登录校验，否则刷新会丢上下文；会话数据取自同一份演示数据源。
import { useEffect } from 'react'
import { useParams } from 'react-router-dom'
import TerminalView from '../terminal/TerminalView'
import { useWorkspace } from '../sessions/store'
import '../styles/focus-view.css'

export default function FocusView() {
  const { sessionId = '' } = useParams()
  const sessions = useWorkspace((state) => state.sessions)
  const session = sessions.find((s) => s.id === sessionId)

  // 浏览器标签页标题：<会话名> - TermDeck
  useEffect(() => {
    const name = session?.name ?? sessionId
    const previous = document.title
    document.title = `${name} - TermDeck`
    return () => { document.title = previous }
  }, [session?.name, sessionId])

  return (
    <div className="focus-view" data-testid="focus-view">
      <div className="focus-view-body">
        <TerminalView
          tabId={`focus-${sessionId}`}
          title={session?.name ?? sessionId}
          sessionId={sessionId}
          host={session?.host}
          port={session?.port}
          user={session?.user}
        />
      </div>
    </div>
  )
}
