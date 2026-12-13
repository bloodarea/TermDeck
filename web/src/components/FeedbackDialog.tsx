// 本地反馈表单与提交成功态，不向后端发送数据。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：重新打开清空表单；成功仅代表本地演示流程完成，不收集真实日志。
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { TitlebarDialog } from './AboutDialog'
import type { DialogProps } from './AboutDialog'

type Errors = { title?: string; body?: string }

function FeedbackForm({ open, onClose }: DialogProps) {
  const [type, setType] = useState('功能建议')
  const [title, setTitle] = useState('')
  const [body, setBody] = useState('')
  const [contact, setContact] = useState('')
  const [attachLog, setAttachLog] = useState(true)
  const [errors, setErrors] = useState<Errors>({})
  const [submitted, setSubmitted] = useState(false)
  const successCloseRef = useRef<HTMLButtonElement>(null)

  // Closing retains the form for its exit; even a quick reopen starts a fresh form.
  useLayoutEffect(() => {
    if (!open) return
    setType('功能建议')
    setTitle('')
    setBody('')
    setContact('')
    setAttachLog(true)
    setErrors({})
    setSubmitted(false)
  }, [open])

  useEffect(() => {
    if (open && submitted) successCloseRef.current?.focus()
  }, [open, submitted])

  const submit = (event: FormEvent) => {
    event.preventDefault()
    const nextErrors: Errors = {}
    if (!title.trim()) nextErrors.title = '请输入反馈标题'
    if (Array.from(body.trim()).length < 10) nextErrors.body = '详细描述至少需要 10 个字'
    setErrors(nextErrors)
    if (nextErrors.title || nextErrors.body) {
      document.getElementById(nextErrors.title ? 'feedback-title' : 'feedback-body')?.focus()
      return
    }
    // 当前版本只完成本地交互；不发送请求、不读取或附加设备日志。
    setSubmitted(true)
  }

  return <TitlebarDialog open={open} onClose={onClose} id="feedback-dialog" title="反馈"
    footer={submitted
      ? <button ref={successCloseRef} type="button" className="td-dialog-button td-dialog-button-primary"
          data-testid="feedback-success-close" onClick={onClose}>关闭</button>
      : <>
          <button type="button" className="td-dialog-button" data-testid="feedback-cancel" onClick={onClose}>取消</button>
          <button type="submit" form="feedback-form" className="td-dialog-button td-dialog-button-primary"
            data-testid="feedback-submit">提交</button>
        </>}>
    {submitted ? <div className="td-dialog-success" role="status" data-testid="feedback-success">
      <span className="td-dialog-success-icon" aria-hidden="true">✓</span>
      <h3>反馈已提交，感谢！</h3>
      <p>本次反馈仅在本地完成演示，未发送至服务器，也未收集日志。</p>
    </div> : <form id="feedback-form" className="td-dialog-form" onSubmit={submit} noValidate>
      <p className="td-dialog-notice">当前为本地反馈演示，提交内容不会发送到服务器。请勿填写密码、私钥或其他凭据。</p>
      <div className="td-dialog-field">
        <label htmlFor="feedback-type">反馈类型</label>
        <select id="feedback-type" data-testid="feedback-type" value={type} onChange={(event) => setType(event.target.value)}>
          <option>功能建议</option><option>问题反馈</option><option>其他</option>
        </select>
      </div>
      <div className="td-dialog-field">
        <label htmlFor="feedback-title">标题 <span className="td-dialog-required">（必填）</span></label>
        <input id="feedback-title" data-testid="feedback-title" placeholder="一句话描述" required
          value={title} aria-invalid={!!errors.title} aria-describedby={errors.title ? 'feedback-title-error' : undefined}
          onChange={(event) => { setTitle(event.target.value); setErrors((current) => ({ ...current, title: undefined })) }} />
        {errors.title && <p className="td-dialog-error" id="feedback-title-error" role="alert">{errors.title}</p>}
      </div>
      <div className="td-dialog-field">
        <label htmlFor="feedback-body">详细描述 <span className="td-dialog-required">（必填，至少 10 字）</span></label>
        <textarea id="feedback-body" data-testid="feedback-body" placeholder="请详细描述你遇到的问题或建议" required
          rows={5} value={body} aria-invalid={!!errors.body} aria-describedby={errors.body ? 'feedback-body-error' : undefined}
          onChange={(event) => { setBody(event.target.value); setErrors((current) => ({ ...current, body: undefined })) }} />
        {errors.body && <p className="td-dialog-error" id="feedback-body-error" role="alert">{errors.body}</p>}
      </div>
      <div className="td-dialog-field">
        <label htmlFor="feedback-contact">联系方式（选填）</label>
        <input id="feedback-contact" data-testid="feedback-contact" placeholder="邮箱或其它联系方式"
          value={contact} onChange={(event) => setContact(event.target.value)} />
      </div>
      <div className="td-dialog-field">
        <label className="td-dialog-checkbox" htmlFor="feedback-attach-log">
          <input type="checkbox" id="feedback-attach-log" data-testid="feedback-attach-log" checked={attachLog}
            aria-describedby="feedback-log-hint" onChange={(event) => setAttachLog(event.target.checked)} />附加日志
        </label>
        <small id="feedback-log-hint">帮助定位问题，不含任何凭据</small>
      </div>
    </form>}
  </TitlebarDialog>
}

export default function FeedbackDialog({ open, onClose }: DialogProps) {
  const [isMounted, setIsMounted] = useState(open)
  // Retain the form as well as its dialog frame until the shared exit finishes.
  useEffect(() => {
    if (open) { setIsMounted(true); return }
    const duration = getComputedStyle(document.documentElement).getPropertyValue('--duration-modal-out').trim()
    const parsedDuration = Number.parseFloat(duration)
    const delay = Number.isFinite(parsedDuration) ? parsedDuration * (duration.endsWith('ms') ? 1 : 1000) : 150
    const timer = window.setTimeout(() => setIsMounted(false), delay)
    return () => window.clearTimeout(timer)
  }, [open])

  return open || isMounted ? <FeedbackForm open={open} onClose={onClose} /> : null
}
