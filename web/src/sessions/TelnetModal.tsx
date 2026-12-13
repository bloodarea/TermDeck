// Telnet 会话弹窗：按 24 栅格呈现连接参数并通过会话 API 保存/连接。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
import { useT } from '../lib/i18n'
import { useEffect, useRef, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { IconClose } from '../icons'
import { api, ApiError, errorMessage, type SessionWrite } from '../lib/api'
import { useWorkspace } from './store'
import '../styles/modal.css'
import '../styles/session-modals.css'

const emptyDraft = () => ({
  name: '', group: '', host: '', port: '23', encoding: 'utf-8', savedSession: true,
  description: '', inputMode: 'character', inputLineFeed: '保持', outputMode: 'character', outputLineFeed: '保持',
})
type TelnetDraft = ReturnType<typeof emptyDraft>
type TelnetSubmitData = Omit<TelnetDraft, 'port'> & { port: number }
export interface TelnetModalProps {
  open: boolean
  mode?: 'create' | 'edit'
  initialData?: Partial<TelnetDraft>
  /** 触发点相对视口中心的偏移，用于「从点击处展开 / 收回」动画 */
  origin?: { x: number; y: number }
  onCancel: () => void
  onSubmit: (data: TelnetSubmitData) => void
  onConnect?: (data: TelnetSubmitData, target: 'current' | 'window') => void
}

type SelectOption = { value: string; label?: string }
function SelectControl({
  id, testId, value, options, onChange,
}: {
  id: string
  testId: string
  value: string
  options: SelectOption[]
  onChange: (value: string) => void
}) {
  const t = useT()
  return (
    <span className="session-protocol-select-wrap">
      <select id={id} data-testid={testId} className="session-modal-control" value={value} onChange={(event) => onChange(event.target.value)}>
        {options.map((option) => <option key={option.value} value={option.value}>{t(option.label ?? option.value)}</option>)}
      </select>
      <span className="session-protocol-select-arrow" aria-hidden="true" />
    </span>
  )
}

function ProtocolField({ children, className = '' }: { children: ReactNode; className?: string }) {
  return <div className={`session-modal-field session-protocol-field${className ? ` ${className}` : ''}`}>{children}</div>
}

function RequiredLabel({ htmlFor, children }: { htmlFor: string; children: ReactNode }) {
  return <label htmlFor={htmlFor}><span className="session-protocol-required" aria-hidden="true">*</span>{children}</label>
}

const modeOptions: SelectOption[] = [
  { value: 'character', label: '一般(按您输入时发送)' },
  { value: 'line', label: '逐行' },
]
const lineFeedOptions: SelectOption[] = ['保持', 'CR', 'LF', 'CRLF', '过滤'].map((value) => ({ value }))

export function telnetPayload(data: TelnetSubmitData): SessionWrite {
  return {
    protocol: 'telnet', name: data.name.trim(), host: data.host.trim(), port: data.port,
    group: data.group.trim() || '默认', color: '', remark: data.description.trim(), encoding: data.encoding,
    agentAllowed: false, options: { inputMode: data.inputMode, outputMode: data.outputMode, inputLineFeed: data.inputLineFeed, outputLineFeed: data.outputLineFeed },
  }
}

export default function TelnetModal({ origin,  open, mode = 'create', initialData, onCancel, onSubmit, onConnect }: TelnetModalProps) {
  const t = useT()
  const [isMounted, setIsMounted] = useState(open)
  const [draft, setDraft] = useState(() => ({ ...emptyDraft(), ...initialData }))
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [saving, setSaving] = useState(false)
  const busy = useRef(false)
  const [saveError, setSaveError] = useState('')
  const refreshSessions = useWorkspace((state) => state.refreshSessions)
  const openTab = useWorkspace((state) => state.openTab)
  const [connectMenuOpen, setConnectMenuOpen] = useState(false)
  const dialogRef = useRef<HTMLDivElement>(null)
  const nameRef = useRef<HTMLInputElement>(null)
  const cancelRef = useRef(onCancel)
  const initialRef = useRef(initialData)
  cancelRef.current = onCancel
  initialRef.current = initialData

  // Keep the portal through its exit animation; reopening cancels stale removal.
  useEffect(() => {
    if (open) {
      setIsMounted(true)
      setDraft({ ...emptyDraft(), ...initialRef.current })
      setErrors({})
      setSaveError('')
      setConnectMenuOpen(false)
      return
    }
    const duration = getComputedStyle(document.documentElement).getPropertyValue('--duration-modal-out').trim()
    const parsed = Number.parseFloat(duration)
    const delay = Number.isFinite(parsed) ? parsed * (duration.endsWith('ms') ? 1 : 1000) : 150
    const timer = window.setTimeout(() => setIsMounted(false), delay)
    return () => window.clearTimeout(timer)
  }, [open])

  useEffect(() => {
    if (!open || !isMounted) return
    const previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    const previousOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    nameRef.current?.focus()
    const keydown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault()
        cancelRef.current()
      } else if (event.key === 'Tab') {
        const nodes = Array.from(dialogRef.current?.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled)') ?? [])
        const first = nodes[0]
        const last = nodes[nodes.length - 1]
        if (event.shiftKey && (document.activeElement === first || !dialogRef.current?.contains(document.activeElement))) {
          event.preventDefault()
          last?.focus()
        } else if (!event.shiftKey && (document.activeElement === last || !dialogRef.current?.contains(document.activeElement))) {
          event.preventDefault()
          first?.focus()
        }
      }
    }
    document.addEventListener('keydown', keydown)
    return () => {
      document.removeEventListener('keydown', keydown)
      document.body.style.overflow = previousOverflow
      previousFocus?.focus()
    }
  }, [open, isMounted])

  const update = <K extends keyof TelnetDraft>(key: K, value: TelnetDraft[K]) => {
    setDraft((current) => ({ ...current, [key]: value }))
    setErrors((current) => ({ ...current, [key]: '' }))
  }
  const validate = () => {
    const next: Record<string, string> = {}
    if (!draft.name.trim()) next.name = t("请输入会话名称")
    if (!draft.host.trim()) next.host = t("请输入主机地址")
    const port = Number(draft.port)
    if (!draft.port.trim() || !Number.isInteger(port) || port < 1 || port > 65535) next.port = t("端口范围为 1–65535")
    setErrors(next)
    const first = Object.keys(next)[0]
    if (first) dialogRef.current?.querySelector<HTMLElement>(`[data-testid="telnet-${first}"]`)?.focus()
    return !first
  }
  const submitData = (): TelnetSubmitData => ({
    ...draft,
    name: draft.name.trim(),
    group: draft.group.trim() || '默认',
    host: draft.host.trim(),
    port: Number(draft.port),
    description: draft.description.trim(),
  })
  const save = async (target?: 'current' | 'window') => {
    setConnectMenuOpen(false)
    if (busy.current || !validate()) return
    busy.current = true
    setSaving(true)
    setSaveError('')
    const data = submitData()
    try {
      const { session } = await api.sessions.create(telnetPayload(data))
      // Persisted success must not be retried as another POST if list refresh fails.
      try { await refreshSessions() } catch (error) { if (error instanceof ApiError && error.status === 401) { onCancel(); return } /* Sidebar owns the readable list error. */ }
      useWorkspace.setState((state) => ({ sessions: [...state.sessions.filter((item) => item.id !== session.id), session] }))
      if (target) openTab(session)
      if (target && onConnect) onConnect(data, target)
      else onSubmit(data)
      onCancel()
    } catch (error) { setSaveError(errorMessage(error)) }
    finally { busy.current = false; setSaving(false) }
  }
  const submit = (event: FormEvent<HTMLFormElement>) => { event.preventDefault(); return save() }
  const connect = (target: 'current' | 'window') => save(target)
  const switchValue = (key: 'savedSession') => update(key, !draft[key])

  if (!open && !isMounted) return null
  return createPortal(
    <div inert={!open} className={`modal-mask protocol-modal-mask${open ? '' : ' is-closing'}`} data-testid="telnet-mask" style={{ '--modal-origin-x': `${origin?.x ?? 0}px`, '--modal-origin-y': `${origin?.y ?? 0}px` } as React.CSSProperties} onMouseDown={(event) => { if (event.target === event.currentTarget) onCancel() }}>
      <div ref={dialogRef} className="modal session-modal session-creation-modal telnet-session-modal" data-testid="telnet-modal" role="dialog" aria-modal="true" aria-labelledby="telnet-title">
        <div className="modal-header">
          <h2 id="telnet-title">{mode === 'edit' ? t("编辑Telnet会话") : t("新建Telnet会话")}</h2>
          <button type="button" className="session-modal-close" aria-label={t("关闭")} data-testid="telnet-close" onClick={onCancel}><IconClose size={16} /></button>
        </div>
        <form className="modal-body protocol-modal-body" noValidate onSubmit={submit}>
          <div className="session-protocol-grid session-protocol-grid-telnet">
            <div className="session-protocol-pair">
              <ProtocolField>
                <label htmlFor="telnet-name">{t("会话名称")}</label>
                <input ref={nameRef} id="telnet-name" data-testid="telnet-name" className="session-modal-control" required autoComplete="off" value={draft.name} aria-invalid={Boolean(errors.name)} aria-describedby={errors.name ? 'telnet-name-error' : undefined} onChange={(event) => update('name', event.target.value)} />
                {errors.name && <p id="telnet-name-error" className="session-modal-error" role="alert">{errors.name}</p>}
              </ProtocolField>
              <ProtocolField>
                <label htmlFor="telnet-group">{t("会话分组")}</label>
                <input id="telnet-group" data-testid="telnet-group" className="session-modal-control" placeholder={t("默认")} value={draft.group} onChange={(event) => update('group', event.target.value)} />
              </ProtocolField>
            </div>
            <div className="session-protocol-pair">
              <ProtocolField>
                <RequiredLabel htmlFor="telnet-host">{t("主机地址")}</RequiredLabel>
                <input id="telnet-host" data-testid="telnet-host" className="session-modal-control" required autoComplete="off" value={draft.host} aria-invalid={Boolean(errors.host)} aria-describedby={errors.host ? 'telnet-host-error' : undefined} onChange={(event) => update('host', event.target.value)} />
                {errors.host && <p id="telnet-host-error" className="session-modal-error" role="alert">{errors.host}</p>}
              </ProtocolField>
              <ProtocolField>
                <RequiredLabel htmlFor="telnet-port">{t("端口")}</RequiredLabel>
                <input id="telnet-port" data-testid="telnet-port" className="session-modal-control" required inputMode="numeric" value={draft.port} aria-invalid={Boolean(errors.port)} aria-describedby={errors.port ? 'telnet-port-error' : undefined} onChange={(event) => update('port', event.target.value)} />
                {errors.port && <p id="telnet-port-error" className="session-modal-error" role="alert">{errors.port}</p>}
              </ProtocolField>
            </div>
            <div className="session-protocol-pair">
              <ProtocolField className="session-protocol-toggle-field">
                <label id="telnet-saved-label" htmlFor="telnet-saved">{t("保存会话")}</label>
                <button id="telnet-saved" data-testid="telnet-saved" className="session-protocol-switch" type="button" role="switch" aria-labelledby="telnet-saved-label" aria-checked={draft.savedSession} onClick={() => switchValue('savedSession')}><span /></button>
              </ProtocolField>
              <ProtocolField>
                <label htmlFor="telnet-encoding">{t("终端编码")}</label>
                <SelectControl id="telnet-encoding" testId="telnet-encoding" value={draft.encoding} options={['utf-8', 'gbk', 'gb2312'].map((value) => ({ value }))} onChange={(value) => update('encoding', value)} />
              </ProtocolField>
            </div>
            <div className="session-protocol-pair">
              <ProtocolField>
                <label htmlFor="telnet-input-mode">{t("输入模式")}</label>
                <SelectControl id="telnet-input-mode" testId="telnet-input-mode" value={draft.inputMode} options={modeOptions} onChange={(value) => update('inputMode', value)} />
              </ProtocolField>
              <ProtocolField>
                <label htmlFor="telnet-output-mode">{t("输出模式")}</label>
                <SelectControl id="telnet-output-mode" testId="telnet-output-mode" value={draft.outputMode} options={[{ value: 'character', label: t("一般(按收到的原有样式显示输出)") }, { value: 'line', label: t("逐行") }]} onChange={(value) => update('outputMode', value)} />
              </ProtocolField>
            </div>
            <div className="session-protocol-pair">
              <ProtocolField>
                <label htmlFor="telnet-input-lf">{t("输入换行符")}</label>
                <SelectControl id="telnet-input-lf" testId="telnet-input-lf" value={draft.inputLineFeed} options={lineFeedOptions} onChange={(value) => update('inputLineFeed', value)} />
              </ProtocolField>
              <ProtocolField>
                <label htmlFor="telnet-output-lf">{t("输出换行符")}</label>
                <SelectControl id="telnet-output-lf" testId="telnet-output-lf" value={draft.outputLineFeed} options={lineFeedOptions} onChange={(value) => update('outputLineFeed', value)} />
              </ProtocolField>
            </div>
            <div className="session-protocol-description session-modal-field session-protocol-field">
              <label htmlFor="telnet-desc">{t("会话描述")}</label>
              <textarea id="telnet-desc" data-testid="telnet-desc" className="session-modal-control session-modal-remark-textarea" placeholder={t("请输入会话描述")} value={draft.description} onChange={(event) => update('description', event.target.value)} />
            </div>
          </div>
          {saveError && <p className="session-modal-error" role="alert" data-testid="telnet-error">{saveError}</p>}
          <footer className="session-modal-footer session-protocol-footer" aria-busy={saving}>
            <div className="session-protocol-actions">
              <div className="session-protocol-connect">
                <button type="button" className="session-modal-button session-modal-button-primary session-protocol-connect-main" data-testid="telnet-connect" onClick={() => connect('current')}>{t("连接")}</button>
                <button type="button" className="session-modal-button session-modal-button-primary session-protocol-connect-trigger" data-testid="telnet-connect-menu-trigger" aria-label={t("连接选项")} aria-haspopup="menu" aria-expanded={connectMenuOpen} onClick={() => setConnectMenuOpen((value) => !value)}>▾</button>
                {connectMenuOpen && <div className="session-protocol-connect-menu" role="menu" data-testid="telnet-connect-menu">
                  <button type="button" role="menuitem" data-testid="telnet-connect-menu-current" onClick={() => connect('current')}>{t("连接")}</button>
                  <button type="button" role="menuitem" data-testid="telnet-connect-menu-window" onClick={() => connect('window')}>{t("子窗口打开")}</button>
                </div>}
              </div>
              <button type="submit" className="session-modal-button session-protocol-save" data-testid="telnet-submit" disabled={saving}>{t("保存")}</button>
              <button type="button" className="session-modal-button session-protocol-cancel" data-testid="telnet-cancel" onClick={onCancel}>{t("取消")}</button>
            </div>
          </footer>
        </form>
      </div>
    </div>, document.body,
  )
}
