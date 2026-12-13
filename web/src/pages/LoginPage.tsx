// 登录页：真实 Cookie 登录，凭证仅驻留组件内存。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：口令只存在于组件内存，禁止写入 localStorage/sessionStorage；提交走 HttpOnly Cookie。
import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api, ApiError, errorMessage } from '../lib/api'

export default function LoginPage() {
  const navigate = useNavigate()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [submitting, setSubmitting] = useState(false)
  useEffect(() => {
    let active = true
    // GET /api/auth/me：已有 Cookie 时不重复显示登录表单。
    api.auth.me().then(() => { if (active) navigate('/workspace', { replace: true }) }).catch((cause: unknown) => {
      if (active && !(cause instanceof ApiError && cause.status === 401)) setError(errorMessage(cause))
    })
    return () => { active = false }
  }, [navigate])
  const login = async () => {
    if (submitting) return
    setSubmitting(true)
    setError('')
    try {
      // POST /api/auth/login：令牌只由 HttpOnly Cookie 保存。
      await api.auth.login(username.trim(), password)
      setPassword('')
      navigate('/workspace', { replace: true })
    } catch (cause) { setError(errorMessage(cause)) }
    finally { setSubmitting(false) }
  }

  return (
    <div className="login-wrap">
      <form
        className="login-card"
        data-testid="login-form"
        onSubmit={(e) => {
          e.preventDefault()
          void login()
        }}
      >
        <h1>TermDeck</h1>
        <p className="hint">Web SSH 终端工作台</p>

        <div className="field">
          <label htmlFor="username">用户名</label>
          <input
            id="username"
            className="session-modal-control"
            data-testid="login-username"
            autoComplete="username"
            value={username}
            onChange={(e) => setUsername(e.target.value)}
          />
        </div>

        <div className="field">
          <label htmlFor="password">密码</label>
          <input
            id="password"
            type="password"
            className="session-modal-control"
            data-testid="login-password"
            autoComplete="current-password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </div>

        <button
          type="submit"
          className="session-modal-button session-modal-button-primary"
          data-testid="login-submit"
          disabled={submitting}
          aria-busy={submitting}
          style={{ width: '100%' }}
        >
          进入工作区
        </button>
        <p className="hint" style={{ marginBottom: 0 }}>
          当前由口令保护（标准/严格模式）。只在这台电脑自己用？登录后在「设置」里把保险库模式切回
          「便捷」，之后双击启动即可直接进入。
        </p>
        {error && <p className="session-modal-error" data-testid="login-error" role="alert">{error}</p>}
      </form>
    </div>
  )
}
