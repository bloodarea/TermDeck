// 串口会话弹窗：按 24 栅格呈现串口参数，真实保存与测试均交给后端。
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
  name: '', group: '', device: '', baud: '9600', dataBits: '8', stopBits: '1', parity: 'none',
  savedSession: true, rtscts: false, xoff: false, xon: false, xany: false,
  inputMode: 'character', outputMode: 'character', inputLineFeed: '保持', outputLineFeed: '过滤', description: '',
})
type SerialDraft = ReturnType<typeof emptyDraft>
type SerialSubmitData = Omit<SerialDraft, 'baud' | 'dataBits' | 'stopBits'> & { baud: number; dataBits: number; stopBits: number }
export interface SerialModalProps {
  open: boolean
  mode?: 'create' | 'edit'
  initialData?: Partial<SerialDraft>
  /** 触发点相对视口中心的偏移，用于「从点击处展开 / 收回」动画 */
  origin?: { x: number; y: number }
  onCancel: () => void
  onSubmit: (data: SerialSubmitData) => void
  onConnect?: (data: SerialSubmitData, target: 'current' | 'window') => void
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
const inputLineFeedOptions: SelectOption[] = ['保持', 'CR', 'LF', 'CRLF', '过滤'].map((value) => ({ value }))
const outputLineFeedOptions = inputLineFeedOptions
const serialSelects = {
  baud: ['9600', '19200', '38400', '57600', '115200'],
  dataBits: ['5', '6', '7', '8'],
  stopBits: ['1', '1.5', '2'],
  parity: ['none', 'odd', 'even'],
} as const

export function serialPayload(data: SerialSubmitData): SessionWrite {
  return {
    protocol: 'serial', name: data.name.trim(), group: data.group.trim() || '默认', color: '',
    remark: data.description.trim(), encoding: 'utf-8', agentAllowed: false,
    options: { serialPort: data.device.trim(), baud: data.baud },
  }
}

export default function SerialModal({ origin,  open, mode = 'create', initialData, onCancel, onSubmit, onConnect }: SerialModalProps) {
  const t = useT()
  const [isMounted, setIsMounted] = useState(open)
  const [draft, setDraft] = useState(() => ({ ...emptyDraft(), ...initialData }))
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [connectMenuOpen, setConnectMenuOpen] = useState(false)
  const [testResult, setTestResult] = useState('')
  const [saveError, setSaveError] = useState('')
  const [testing, setTesting] = useState(false)
  const [saving, setSaving] = useState(false)
  const busy = useRef(false)
  const generation = useRef(0)
  const refreshSessions = useWorkspace((state) => state.refreshSessions)
  const openTab = useWorkspace((state) => state.openTab)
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
      setTestResult('')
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

  useEffect(() => { ++generation.current; return () => { ++generation.current } }, [open])

  const update = <K extends keyof SerialDraft>(key: K, value: SerialDraft[K]) => {
    ++generation.current
    setDraft((current) => ({ ...current, [key]: value }))
    setErrors((current) => ({ ...current, [key]: '' }))
    setTestResult('')
  }
  const validate = (requireName = true) => {
    const next: Record<string, string> = {}
    if (requireName && !draft.name.trim()) next.name = t("请输入会话名称")
    if (!draft.device.trim()) next.device = t("请选择或输入设备")
    if (!Number.isInteger(Number(draft.baud)) || Number(draft.baud) <= 0) next.baud = t("请输入有效波特率")
    setErrors(next)
    const first = Object.keys(next)[0]
    if (first) dialogRef.current?.querySelector<HTMLElement>(`[data-testid="serial-${first}"]`)?.focus()
    return !first
  }
  const submitData = (): SerialSubmitData => ({
    ...draft,
    name: draft.name.trim(),
    group: draft.group.trim() || '默认',
    device: draft.device.trim(),
    baud: Number(draft.baud),
    dataBits: Number(draft.dataBits),
    stopBits: Number(draft.stopBits),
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
      const { session } = await api.sessions.create(serialPayload(data))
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
  const testConnection = async () => {
    if (busy.current || !validate(false)) return
    busy.current = true
    setTesting(true)
    setSaveError('')
    setTestResult('')
    const current = ++generation.current
    try {
      const result = await api.sessions.test({ protocol: 'serial', options: { serialPort: draft.device.trim(), baud: Number(draft.baud) } })
      if (current !== generation.current) return
      if (result.ok) setTestResult(result.message || t("串口测试成功"))
      else setSaveError(result.error.message || t("串口不可用，请检查设备与权限"))
    } catch (error) { if (current === generation.current) setSaveError(errorMessage(error)) }
    finally { busy.current = false; setTesting(false) }
  }
  const switchFields = [
    { key: 'rtscts', id: 'rtscts', label: 'RTS / CTS' },
    { key: 'xoff', id: 'xoff', label: 'XOFF' },
    { key: 'xon', id: 'xon', label: 'XON' },
    { key: 'xany', id: 'xany', label: 'Xany' },
  ] as const

  if (!open && !isMounted) return null
  return createPortal(
    <div inert={!open} className={`modal-mask protocol-modal-mask${open ? '' : ' is-closing'}`} data-testid="serial-mask" style={{ '--modal-origin-x': `${origin?.x ?? 0}px`, '--modal-origin-y': `${origin?.y ?? 0}px` } as React.CSSProperties} onMouseDown={(event) => { if (event.target === event.currentTarget) onCancel() }}>
      <div ref={dialogRef} className="modal session-modal session-creation-modal serial-session-modal" data-testid="serial-modal" role="dialog" aria-modal="true" aria-labelledby="serial-title">
        <div className="modal-header">
          <h2 id="serial-title">{mode === 'edit' ? t("编辑串口会话") : t("新建串口会话")}</h2>
          <button type="button" className="session-modal-close" aria-label={t("关闭")} data-testid="serial-close" onClick={onCancel}><IconClose size={16} /></button>
        </div>
        <form className="modal-body protocol-modal-body" noValidate onSubmit={submit}>
          <div className="session-protocol-grid session-protocol-grid-serial">
            <div className="session-protocol-pair">
              <ProtocolField>
                <label htmlFor="serial-name">{t("会话名称")}</label>
                <input ref={nameRef} id="serial-name" data-testid="serial-name" className="session-modal-control" required autoComplete="off" value={draft.name} aria-invalid={Boolean(errors.name)} aria-describedby={errors.name ? 'serial-name-error' : undefined} onChange={(event) => update('name', event.target.value)} />
                {errors.name && <p id="serial-name-error" className="session-modal-error" role="alert">{errors.name}</p>}
              </ProtocolField>
              <ProtocolField>
                <label htmlFor="serial-group">{t("会话分组")}</label>
                <input id="serial-group" data-testid="serial-group" className="session-modal-control" placeholder={t("默认")} value={draft.group} onChange={(event) => update('group', event.target.value)} />
              </ProtocolField>
            </div>
            <div className="session-protocol-pair">
              <ProtocolField>
                <RequiredLabel htmlFor="serial-device">{t("设备")}</RequiredLabel>
                <span className="session-protocol-select-wrap session-protocol-device-wrap">
                  <input id="serial-device" data-testid="serial-device" className="session-modal-control" list="serial-device-options" role="combobox" aria-autocomplete="list" required placeholder={t("请选择或输入设备")} autoComplete="off" value={draft.device} aria-invalid={Boolean(errors.device)} aria-describedby={errors.device ? 'serial-device-error' : undefined} onChange={(event) => update('device', event.target.value)} />
                  <datalist id="serial-device-options" />
                  <span className="session-protocol-select-arrow" aria-hidden="true" />
                </span>
                {errors.device && <p id="serial-device-error" className="session-modal-error" role="alert">{errors.device}</p>}
              </ProtocolField>
              <ProtocolField>
                <RequiredLabel htmlFor="serial-baud">{t("波特率")}</RequiredLabel>
                <SelectControl id="serial-baud" testId="serial-baud" value={draft.baud} options={serialSelects.baud.map((value) => ({ value }))} onChange={(value) => update('baud', value)} />
              </ProtocolField>
            </div>
            <div className="session-protocol-pair">
              <ProtocolField>
                <label htmlFor="serial-dataBits">{t("数据位数")}</label>
                <SelectControl id="serial-dataBits" testId="serial-dataBits" value={draft.dataBits} options={serialSelects.dataBits.map((value) => ({ value }))} onChange={(value) => update('dataBits', value)} />
              </ProtocolField>
              <ProtocolField>
                <label htmlFor="serial-stopBits">{t("停止位")}</label>
                <SelectControl id="serial-stopBits" testId="serial-stopBits" value={draft.stopBits} options={serialSelects.stopBits.map((value) => ({ value }))} onChange={(value) => update('stopBits', value)} />
              </ProtocolField>
            </div>
            <div className="session-protocol-pair">
              <ProtocolField className="session-protocol-toggle-field">
                <label id="serial-parity-label" htmlFor="serial-parity">{t("校验位")}</label>
                <SelectControl id="serial-parity" testId="serial-parity" value={draft.parity} options={serialSelects.parity.map((value) => ({ value }))} onChange={(value) => update('parity', value)} />
              </ProtocolField>
              <ProtocolField className="session-protocol-toggle-field">
                <label id="serial-saved-label" htmlFor="serial-saved">{t("保存会话")}</label>
                <button id="serial-saved" data-testid="serial-saved" className="session-protocol-switch" type="button" role="switch" aria-labelledby="serial-saved-label" aria-checked={draft.savedSession} onClick={() => update('savedSession', !draft.savedSession)}><span /></button>
              </ProtocolField>
            </div>
            <div className="session-protocol-pair">
              {switchFields.filter((field) => field.key === 'rtscts' || field.key === 'xoff').map((field) => <ProtocolField className="session-protocol-toggle-field" key={field.key}>
                <label id={`serial-${field.id}-label`} htmlFor={`serial-${field.id}`}>{field.label}</label>
                <button id={`serial-${field.id}`} data-testid={`serial-${field.id}`} className="session-protocol-switch" type="button" role="switch" aria-labelledby={`serial-${field.id}-label`} aria-checked={draft[field.key]} onClick={() => update(field.key, !draft[field.key])}><span /></button>
              </ProtocolField>)}
            </div>
            <div className="session-protocol-pair">
              {switchFields.filter((field) => field.key === 'xon' || field.key === 'xany').map((field) => <ProtocolField className="session-protocol-toggle-field" key={field.key}>
                <label id={`serial-${field.id}-label`} htmlFor={`serial-${field.id}`}>{field.label}</label>
                <button id={`serial-${field.id}`} data-testid={`serial-${field.id}`} className="session-protocol-switch" type="button" role="switch" aria-labelledby={`serial-${field.id}-label`} aria-checked={draft[field.key]} onClick={() => update(field.key, !draft[field.key])}><span /></button>
              </ProtocolField>)}
            </div>
            <div className="session-protocol-pair">
              <ProtocolField>
                <label htmlFor="serial-input-mode">{t("输入模式")}</label>
                <SelectControl id="serial-input-mode" testId="serial-input-mode" value={draft.inputMode} options={modeOptions} onChange={(value) => update('inputMode', value)} />
              </ProtocolField>
              <ProtocolField>
                <label htmlFor="serial-output-mode">{t("输出模式")}</label>
                <SelectControl id="serial-output-mode" testId="serial-output-mode" value={draft.outputMode} options={[{ value: 'character', label: t("一般(按收到的原有样式显示输出)") }, { value: 'line', label: t("逐行") }]} onChange={(value) => update('outputMode', value)} />
              </ProtocolField>
            </div>
            <div className="session-protocol-pair">
              <ProtocolField>
                <label htmlFor="serial-input-lf">{t("输入换行符")}</label>
                <SelectControl id="serial-input-lf" testId="serial-input-lf" value={draft.inputLineFeed} options={inputLineFeedOptions} onChange={(value) => update('inputLineFeed', value)} />
              </ProtocolField>
              <ProtocolField>
                <label htmlFor="serial-output-lf">{t("输出换行符")}</label>
                <SelectControl id="serial-output-lf" testId="serial-output-lf" value={draft.outputLineFeed} options={outputLineFeedOptions} onChange={(value) => update('outputLineFeed', value)} />
              </ProtocolField>
            </div>
            <div className="session-protocol-description session-modal-field session-protocol-field">
              <label htmlFor="serial-desc">{t("会话描述")}</label>
              <textarea id="serial-desc" data-testid="serial-desc" className="session-modal-control session-modal-remark-textarea" placeholder={t("请输入会话描述")} value={draft.description} onChange={(event) => update('description', event.target.value)} />
            </div>
          </div>
          {saveError && <p className="session-modal-error" role="alert" data-testid="serial-error">{saveError}</p>}
          {testResult && <p className="session-protocol-status" role="status" data-testid="serial-test-result">{testResult}</p>}
          <footer className="session-modal-footer session-protocol-footer">
            <div className="session-protocol-actions">
              <button type="button" className="session-modal-button session-protocol-test" data-testid="serial-test" disabled={saving || testing} aria-busy={testing} onClick={testConnection}>{testing ? t("测试中…") : t("测试连接")}</button>
              <div className="session-protocol-connect">
                <button type="button" className="session-modal-button session-modal-button-primary session-protocol-connect-main" data-testid="serial-connect" onClick={() => connect('current')}>{t("连接")}</button>
                <button type="button" className="session-modal-button session-modal-button-primary session-protocol-connect-trigger" data-testid="serial-connect-menu-trigger" aria-label={t("连接选项")} aria-haspopup="menu" aria-expanded={connectMenuOpen} onClick={() => setConnectMenuOpen((value) => !value)}>▾</button>
                {connectMenuOpen && <div className="session-protocol-connect-menu" role="menu" data-testid="serial-connect-menu">
                  <button type="button" role="menuitem" data-testid="serial-connect-menu-current" onClick={() => connect('current')}>{t("连接")}</button>
                  <button type="button" role="menuitem" data-testid="serial-connect-menu-window" onClick={() => connect('window')}>{t("子窗口打开")}</button>
                </div>}
              </div>
              <button type="submit" className="session-modal-button session-protocol-save" data-testid="serial-submit" disabled={saving || testing}>{t("保存")}</button>
              <button type="button" className="session-modal-button session-protocol-cancel" data-testid="serial-cancel" onClick={onCancel}>{t("取消")}</button>
            </div>
          </footer>
        </form>
      </div>
    </div>, document.body,
  )
}
