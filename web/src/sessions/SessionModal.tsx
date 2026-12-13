// 会话编辑/创建：SSH 五子表单与协议专用字段，凭证仅驻留组件内存。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：退出动画保留 portal；关闭、提交或切换认证方式时清除凭证，不写入 Web Storage。
import { useT } from '../lib/i18n'
import { useEffect, useRef, useState } from 'react'
import type { FormEvent, JSX } from 'react'
import { createPortal } from 'react-dom'
import { IconClose } from '../icons'
import BasicForm, { SshField } from './BasicForm'
import { api, ApiError, errorMessage, safeOptions, type SessionSummary, type SessionWrite, type SessionCredential, type SessionTestPayload } from '../lib/api'
import { useWorkspace } from './store'
import '../styles/modal.css'

export interface ForwardRule {
  id: number
  type: 'local' | 'remote' | 'dynamic'
  localPort: string
  targetHost: string
  targetPort: string
}

export interface SessionDraft {
  name: string
  host: string
  port: number
  user: string
  authType: 'password' | 'privatekey' | 'interactive'
  secret: string
  group: string
  remark: string
  keyPassword: string
  encoding: string
  x11: boolean
  protocol: 'auto' | 'ipv4' | 'ipv6'
  savedSession: boolean
  savedPassword: boolean
  proxy: { enabled: boolean; host: string; port: string; type: 'http' | 'socks4' | 'socks5'; user: string; password: string }
  jump?: { host: string; port: string; username: string; password: string; privateKey: string }
  advancedEdited?: boolean
  loginScriptDelayMs?: number
  logTranscript?: boolean
  forwards: ForwardRule[]
  presetScript: string
  loggerType: 'noLogger' | 'logger'
  loggerWay: 'cover' | 'append'
  loggerName: string
  loggerPath: string
  loggerSize: string
  loggerFormat: string
  sessionProtocol?: SessionSummary['protocol']
  serialPort?: string
  baud?: number
  connectionTarget?: 'tab' | 'window'
}

export interface SessionModalProps {
  open: boolean
  mode: 'create' | 'edit'
  sessionId?: string
  initial?: Partial<SessionSummary>
  onCancel: () => void
  onSubmit: (draft: SessionDraft) => void
  /** 触发点相对视口中心的偏移，用于「从点击处展开」动画；缺省为居中缩放 */
  origin?: { x: number; y: number }
}

export type FieldErrors = Partial<Record<'name' | 'host' | 'port' | 'user', string>>
export interface SessionFormProps {
  draft: SessionDraft
  update: <K extends keyof SessionDraft>(key: K, value: SessionDraft[K]) => void
}
type Tab = 'basic' | 'proxy' | 'forward' | 'preset' | 'logger' | 'advanced'
const tabs: { id: Tab; label: string }[] = [
  { id: 'basic', label: '基础配置' }, { id: 'proxy', label: '代理' },
  { id: 'forward', label: '端口转发' }, { id: 'preset', label: '登录脚本' }, { id: 'logger', label: '日志记录' },
  { id: 'advanced', label: '高级' },
]
export function AdvancedForm({ draft, update, saved }: SessionFormProps & { saved?: Partial<SessionSummary> }) {
  const t = useT()
  const proxy = draft.proxy
  const jump = draft.jump ?? { host: '', port: '22', username: '', password: '', privateKey: '' }
  return <div className="ssh-form-grid" data-testid="session-advanced-section">
    <SshField label={t("代理类型")} id="session-advanced-proxy-type" span={24}><select id="session-advanced-proxy-type" data-testid="session-advanced-proxy-type" className="session-modal-control" value={proxy.enabled ? proxy.type : 'none'} onChange={event => update('proxy', { ...proxy, enabled: event.target.value !== 'none', type: event.target.value === 'socks5' ? 'socks5' : 'http' })}><option value="none">{t("无")}</option><option value="socks5">SOCKS5</option><option value="http">HTTP</option></select></SshField>
    {(['host', 'port', 'user', 'password'] as const).map(key => <SshField key={key} label={{ host: t("代理主机"), port: t("代理端口"), user: t("代理用户名"), password: t("代理密码") }[key]} id={`session-advanced-proxy-${key}`}><input id={`session-advanced-proxy-${key}`} data-testid={`session-advanced-proxy-${key}`} className="session-modal-control" type={key === 'password' ? 'password' : key === 'port' ? 'number' : 'text'} min={key === 'port' ? 1 : undefined} max={key === 'port' ? 65535 : undefined} autoComplete={key === 'password' ? 'new-password' : 'off'} disabled={!proxy.enabled} placeholder={key === 'password' && saved?.hasProxyPassword ? t("已保存，留空保持不变") : ''} value={proxy[key]} onChange={event => update('proxy', { ...proxy, [key]: event.target.value })} /></SshField>)}
    <p id="session-advanced-jump-help-text" className="ssh-span-24" data-testid="session-advanced-jump-help">{t("跳板：主机留空表示禁用。密码与私钥都留空则不修改现有认证方式；填写密码并保存将切换为密码认证并清空旧私钥；填写私钥并保存将切换为密钥认证并清空旧密码。")}</p>
    {(['host', 'port', 'username', 'password'] as const).map(key => <SshField key={key} label={{ host: t("跳板主机"), port: t("跳板端口"), username: t("跳板用户名"), password: t("跳板密码") }[key]} id={`session-advanced-jump-${key}`}><input id={`session-advanced-jump-${key}`} data-testid={`session-advanced-jump-${key}`} className="session-modal-control" type={key === 'password' ? 'password' : key === 'port' ? 'number' : 'text'} min={key === 'port' ? 1 : undefined} max={key === 'port' ? 65535 : undefined} autoComplete={key === 'password' ? 'new-password' : 'off'} aria-describedby={key === 'password' ? 'session-advanced-jump-help-text' : undefined} placeholder={key === 'password' && saved?.hasJumpPassword ? t("已保存，留空保持不变") : ''} value={jump[key]} onChange={event => update('jump', { ...jump, [key]: event.target.value, ...(key === 'password' && event.target.value ? { privateKey: '' } : {}) })} /></SshField>)}
    <SshField label={t("跳板私钥")} id="session-advanced-jump-private-key" span={24}><textarea id="session-advanced-jump-private-key" data-testid="session-advanced-jump-private-key" aria-describedby="session-advanced-jump-help-text" className="session-modal-control" autoComplete="off" spellCheck={false} placeholder={t("仅输入新私钥时修改，不回填已保存私钥")} value={jump.privateKey} onChange={event => update('jump', { ...jump, privateKey: event.target.value, ...(event.target.value ? { password: '' } : {}) })} /></SshField>
    <SshField label={t("登录脚本")} id="session-advanced-login-script" span={24}><textarea id="session-advanced-login-script" data-testid="session-advanced-login-script" className="session-modal-control" rows={5} value={draft.presetScript} onChange={event => update('presetScript', event.target.value)} /></SshField>
    <SshField label={t("行间隔（毫秒）")} id="session-advanced-login-delay"><input id="session-advanced-login-delay" data-testid="session-advanced-login-delay" className="session-modal-control" type="number" min={0} max={10000} value={draft.loginScriptDelayMs ?? 300} onChange={event => update('loginScriptDelayMs', Number(event.target.value))} /></SshField>
    <SshField label={t("会话日志")} id="session-advanced-log-transcript"><input id="session-advanced-log-transcript" data-testid="session-advanced-log-transcript" type="checkbox" checked={draft.logTranscript ?? false} onChange={event => { update('logTranscript', event.target.checked); update('loggerType', event.target.checked ? 'logger' : 'noLogger') }} /></SshField>
    <SshField label={t("X11 转发")} id="session-advanced-x11" span={24}><input id="session-advanced-x11" data-testid="session-advanced-x11" type="checkbox" checked={draft.x11} onChange={event => update('x11', event.target.checked)} /><span>{t("需本机 X server；未安装时连接照常，但无 X 程序可用。")}</span></SshField>
  </div>
}
const record = (value: unknown): Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Record<string, unknown> : {}
const text = (value: unknown, fallback = '') => typeof value === 'string' ? value : fallback
function makeDraft(initial?: SessionModalProps['initial']): SessionDraft {
  const options = initial?.options ?? {}
  const proxy = record(options.proxy)
  const log = record(options.log)
  const forwards: ForwardRule[] = []
  if (Array.isArray(options.forward)) for (const value of options.forward) {
    const rule = record(value)
    if (typeof rule.id === 'number' && (rule.type === 'local' || rule.type === 'remote' || rule.type === 'dynamic')) {
      forwards.push({ id: rule.id, type: rule.type, localPort: text(rule.localPort), targetHost: text(rule.targetHost), targetPort: text(rule.targetPort) })
    }
  }
  return {
    sessionProtocol: initial?.protocol ?? 'ssh', serialPort: text(options.serialPort), baud: typeof options.baud === 'number' ? options.baud : 9600,
    name: initial?.name ?? '', host: initial?.host ?? '', port: initial?.port ?? (initial?.protocol === 'telnet' ? 23 : 22),
    user: initial?.user ?? '', group: initial?.group ?? '', remark: initial?.remark ?? '',
    authType: initial?.authType ?? 'password', secret: '', keyPassword: '', encoding: initial?.encoding ?? 'utf-8', x11: options.x11 === true,
    protocol: options.protocol === 'ipv4' || options.protocol === 'ipv6' ? options.protocol : 'auto', savedSession: true, savedPassword: true,
    proxy: { enabled: proxy.enabled !== false && (proxy.enabled === true || proxy.type === 'socks5' || proxy.type === 'http'), host: text(proxy.host), port: String(proxy.port ?? ''), type: proxy.type === 'socks5' ? 'socks5' : 'http', user: text(proxy.username, text(proxy.user)), password: '' },
    jump: { host: text(record(options.jump).host), port: String(record(options.jump).port ?? 22), username: text(record(options.jump).username), password: '', privateKey: '' },
    loginScriptDelayMs: typeof options.loginScriptDelayMs === 'number' ? options.loginScriptDelayMs : 300,
    logTranscript: options.logTranscript === true,
    forwards, presetScript: text(options.loginScript, text(options.presetScript)), loggerType: options.logTranscript === true || log.type === 'logger' ? 'logger' : 'noLogger', loggerWay: log.way === 'append' ? 'append' : 'cover',
    loggerName: text(log.name), loggerPath: text(log.path), loggerSize: text(log.size, '1000'), loggerFormat: text(log.format, '[%Y-%m-%d %H:%M:%S] %v'),
  }
}

function advancedOptions(draft: SessionDraft, initial?: Partial<SessionSummary>) {
  const jump = draft.jump
  const previous = record(initial?.options?.jump)
  const unchangedJump = jump && jump.host === text(previous.host) && jump.port === String(previous.port ?? 22) && jump.username === text(previous.username)
  return {
    proxy: draft.proxy.enabled ? { type: draft.proxy.type === 'socks5' ? 'socks5' : 'http', host: draft.proxy.host.trim(), port: Number(draft.proxy.port), username: draft.proxy.user.trim() } : {},
    jump: jump?.host.trim() ? unchangedJump ? safeOptions(previous) : { host: jump.host.trim(), port: Number(jump.port), username: jump.username.trim() } : null,
    loginScript: draft.presetScript, loginScriptDelayMs: draft.loginScriptDelayMs ?? 300,
    logTranscript: draft.logTranscript ?? draft.loggerType === 'logger', x11: draft.x11,
  }
}

export function sessionPayload(draft: SessionDraft, initial?: Partial<SessionSummary>): SessionWrite {
  const protocol = draft.sessionProtocol ?? initial?.protocol ?? 'ssh'
  if (protocol !== 'ssh') {
    const common = { name: draft.name.trim(), group: draft.group.trim(), color: initial?.color ?? '', remark: draft.remark.trim(), encoding: draft.encoding, agentAllowed: initial?.agentAllowed ?? false, options: safeOptions(initial?.options ?? {}) }
    if (protocol === 'telnet') return { ...common, protocol, host: draft.host.trim(), port: draft.port }
    if (protocol === 'serial') return { ...common, protocol, options: { ...common.options, serialPort: draft.serialPort?.trim() ?? '', baud: draft.baud ?? 9600 } }
    return { ...common, protocol }
  }
  const credential: SessionCredential = {}
  if (draft.proxy.password) credential.proxyPassword = draft.proxy.password
  if (draft.jump?.password) { credential.jumpPassword = draft.jump.password; credential.jumpPrivateKey = '' }
  if (draft.jump?.privateKey) { credential.jumpPrivateKey = draft.jump.privateKey; credential.jumpPassword = '' }
  if (draft.savedPassword && draft.secret) {
    if (draft.authType === 'privatekey') credential.privateKey = draft.secret
    else if (draft.authType === 'password') credential.password = draft.secret
  }
  if (draft.savedPassword && draft.authType === 'privatekey' && draft.keyPassword) credential.passphrase = draft.keyPassword
  return {
    protocol: 'ssh', name: draft.name.trim(), host: draft.host.trim(), port: draft.port, user: draft.user.trim(), authType: draft.authType,
    group: draft.group.trim(), color: initial?.color ?? '', remark: draft.remark.trim(), encoding: draft.encoding,
    agentAllowed: initial?.agentAllowed ?? false,
    options: {
      ...safeOptions(initial?.options ?? {}), encoding: draft.encoding, protocol: draft.protocol,
      ...advancedOptions(draft, initial),
      forward: draft.forwards, presetScript: draft.presetScript,
      log: { type: draft.loggerType, way: draft.loggerWay, name: draft.loggerName, path: draft.loggerPath, size: draft.loggerSize, format: draft.loggerFormat },
    },
    ...(Object.keys(credential).length ? { credential } : {}),
  }
}

// 测试可使用未勾选「记住密码」的临时凭证，但绝不保存它们。
export function sessionTestPayload(draft: SessionDraft, sessionId?: string): SessionTestPayload {
  if (draft.sessionProtocol === 'telnet') return { protocol: 'telnet', host: draft.host.trim(), port: draft.port }
  if (draft.sessionProtocol === 'serial') return { protocol: 'serial', options: { serialPort: draft.serialPort?.trim() ?? '', baud: draft.baud ?? 9600 } }
  if (draft.sessionProtocol === 'local') return { protocol: 'local' }
  const credential: SessionCredential = {}
  if (draft.secret && draft.authType === 'password') credential.password = draft.secret
  if (draft.secret && draft.authType === 'privatekey') credential.privateKey = draft.secret
  if (draft.keyPassword && draft.authType === 'privatekey') credential.passphrase = draft.keyPassword
  if (draft.proxy.password) credential.proxyPassword = draft.proxy.password
  if (draft.jump?.password) { credential.jumpPassword = draft.jump.password; credential.jumpPrivateKey = '' }
  if (draft.jump?.privateKey) { credential.jumpPrivateKey = draft.jump.privateKey; credential.jumpPassword = '' }
  const hasAdvanced = draft.advancedEdited || draft.x11 || draft.proxy.enabled || Boolean(draft.jump?.host.trim())
  if (sessionId && !Object.keys(credential).length && !hasAdvanced) return { sessionId }
  return {
    host: draft.host.trim(), port: draft.port, user: draft.user.trim(), authType: draft.authType,
    ...(hasAdvanced ? { options: advancedOptions(draft), ...(sessionId ? { sessionId } : {}) } : {}),
    ...(Object.keys(credential).length ? { credential } : {}),
  }
}

export default function SessionModal({ open, mode, sessionId, initial, onCancel, onSubmit, origin }: SessionModalProps): JSX.Element {
  const t = useT()
  const [isMounted, setIsMounted] = useState(open)
  const [draft, setDraft] = useState(() => makeDraft(initial))
  const protocol = draft.sessionProtocol ?? 'ssh'
  const isSsh = protocol === 'ssh'
  const [tab, setTab] = useState<Tab>('basic')
  const [errors, setErrors] = useState<FieldErrors>({})
  const [dropdown, setDropdown] = useState(false)
  const [saving, setSaving] = useState(false)
  const savingRef = useRef(false)
  const [saveError, setSaveError] = useState('')
  const [testing, setTesting] = useState(false)
  const [testResult, setTestResult] = useState('')
  const [testError, setTestError] = useState('')
  const testGeneration = useRef(0)
  const testInFlight = useRef(false)
  const resetTest = () => { ++testGeneration.current; testInFlight.current = false; setTesting(false); setTestResult(''); setTestError('') }
  const refreshSessions = useWorkspace((state) => state.refreshSessions)
  const openTab = useWorkspace((state) => state.openTab)
  const [toast, setToast] = useState('')
  const dialogRef = useRef<HTMLDivElement>(null)
  const nameInputRef = useRef<HTMLInputElement>(null)
  const initialRef = useRef(initial)
  const cancelRef = useRef(onCancel)
  const submitRef = useRef(onSubmit)
  initialRef.current = initial
  cancelRef.current = onCancel
  submitRef.current = onSubmit

  const clearSecrets = () => setDraft(current => ({ ...current, secret: '', keyPassword: '', proxy: { ...current.proxy, password: '' }, jump: current.jump ? { ...current.jump, password: '', privateKey: '' } : undefined }))
  const cancel = () => {
    if (savingRef.current) return
    clearSecrets()
    resetTest()
    setDropdown(false)
    setToast('')
    cancelRef.current()
  }
  useEffect(() => {
    if (open) { setIsMounted(true); return }
    clearSecrets()
    resetTest()
    setDropdown(false)
    setSaveError('')
    const duration = getComputedStyle(document.documentElement).getPropertyValue('--duration-modal-out').trim()
    const parsed = Number.parseFloat(duration)
    const delay = Number.isFinite(parsed) ? parsed * (duration.endsWith('ms') ? 1 : 1000) : 150
    const timer = window.setTimeout(() => setIsMounted(false), delay)
    return () => window.clearTimeout(timer)
  }, [open])

  useEffect(() => {
    if (!isMounted) return
    const bodyOverflow = document.body.style.overflow
    const rootOverflow = document.documentElement.style.overflow
    document.body.style.overflow = 'hidden'
    document.documentElement.style.overflow = 'hidden'
    return () => {
      document.body.style.overflow = bodyOverflow
      document.documentElement.style.overflow = rootOverflow
    }
  }, [isMounted])

  useEffect(() => {
    if (!open) return
    const previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    setDraft(makeDraft(initialRef.current))
    setTab('basic')
    setErrors({})
    resetTest()
    setSaveError('')
    setToast('')
    const focusFrame = requestAnimationFrame(() => nameInputRef.current?.focus())
    const keyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') { event.preventDefault(); cancel(); return }
      if (event.key !== 'Tab') return
      const dialog = dialogRef.current
      if (!dialog) return
      const controls = Array.from(dialog.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled), textarea:not(:disabled), select:not(:disabled), [tabindex="0"]'))
        .filter(element => element.getClientRects().length > 0)
      const first = controls[0]
      const last = controls[controls.length - 1]
      if (event.shiftKey && (document.activeElement === first || !dialog.contains(document.activeElement))) { event.preventDefault(); last?.focus() }
      else if (!event.shiftKey && (document.activeElement === last || !dialog.contains(document.activeElement))) { event.preventDefault(); first?.focus() }
    }
    document.addEventListener('keydown', keyDown)
    return () => { cancelAnimationFrame(focusFrame); document.removeEventListener('keydown', keyDown); previousFocus?.focus() }
    // Reinitialization is keyed only to opening; callback refs stay current.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])
  useEffect(() => {
    if (!toast) return
    const timer = window.setTimeout(() => setToast(''), 1500)
    return () => window.clearTimeout(timer)
  }, [toast])

  useEffect(() => () => { ++testGeneration.current }, [])

  const update: SessionFormProps['update'] = (key, value) => {
    resetTest()
    setDraft(current => key === 'authType'
      ? { ...current, [key]: value, secret: '', keyPassword: '' }
      : { ...current, [key]: value, ...((key === 'proxy' || key === 'jump' || key === 'x11') ? { advancedEdited: true } : {}) })
    if (key in errors) setErrors(current => ({ ...current, [key]: undefined }))
  }
  const validate = (requireName = true) => {
    const next: FieldErrors = {}
    if (requireName && !draft.name.trim()) next.name = t("请输入会话名称")
    else if (requireName && draft.name.length > 50) next.name = t("会话名称不能超过50个字符")
    if ((isSsh || protocol === 'telnet') && !draft.host.trim()) next.host = t("请输入主机地址")
    if (isSsh && !draft.user.trim()) next.user = t("请输入用户名")
    if (isSsh || protocol === 'telnet') {
      if (!draft.port) next.port = t("请输入端口号")
      else if (!Number.isInteger(draft.port) || draft.port < 1 || draft.port > 65535) next.port = t("端口范围为 1–65535")
    }
    if (protocol === 'serial') {
      if (!draft.serialPort?.trim()) next.host = t("请输入串口设备")
      if (!Number.isInteger(draft.baud) || (draft.baud ?? 0) <= 0) next.port = t("请输入有效波特率")
    }
    if (isSsh && !Object.keys(next).length) {
      const validPort = (value: string) => Number.isInteger(Number(value)) && Number(value) >= 1 && Number(value) <= 65535
      const failure = draft.proxy.enabled && (!draft.proxy.host.trim() || !validPort(draft.proxy.port)) ? t("请输入代理主机及有效端口（1–65535）")
        : draft.jump?.host.trim() && (!draft.jump.username.trim() || !validPort(draft.jump.port)) ? t("请输入跳板用户名及有效端口（1–65535）")
          : !Number.isInteger(draft.loginScriptDelayMs ?? 300) || (draft.loginScriptDelayMs ?? 300) < 0 || (draft.loginScriptDelayMs ?? 300) > 10000 ? t("登录脚本间隔必须是 0–10000 毫秒的整数") : ''
      if (failure) { setSaveError(failure); setTab('advanced'); return false }
    }
    setErrors(next)
    if (Object.keys(next).length) {
      setTab('basic')
      requestAnimationFrame(() => dialogRef.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus())
      return false
    }
    return true
  }
  const testConnection = async () => {
    if (savingRef.current || testInFlight.current || !validate(false)) return
    const generation = ++testGeneration.current
    testInFlight.current = true
    setTesting(true)
    setTestResult('')
    setTestError('')
    try {
      const result = await api.sessions.test(sessionTestPayload(draft, sessionId))
      if (generation !== testGeneration.current) return
      if (result.ok) setTestResult(result.fingerprint ? t("连接成功 · 指纹 {fingerprint}", { fingerprint: result.fingerprint }) : result.message || t("连接测试成功"))
      else {
        const message = result.error.code === 'hostkey_unknown' ? t("首次连接需信任该主机")
          : result.error.code === 'hostkey_changed' ? t("主机密钥已变化，可能存在中间人攻击") : result.error.message
        setTestError(`${message}${result.fingerprint ? t(" · 指纹 {fingerprint}", { fingerprint: result.fingerprint }) : ''}`)
      }
    } catch (error) {
      if (generation === testGeneration.current) setTestError(errorMessage(error))
    } finally {
      if (generation === testGeneration.current) { testInFlight.current = false; setTesting(false) }
    }
  }
  const connect = async (connectionTarget?: 'tab' | 'window') => {
    setDropdown(false)
    if (savingRef.current || testInFlight.current || !validate()) return
    resetTest()
    savingRef.current = true
    setSaving(true)
    setSaveError('')
    try {
      const payload = sessionPayload(draft, initialRef.current)
      if (mode === 'edit' && !sessionId) throw new Error(t("缺少会话标识，请关闭后重新编辑"))
      const { session } = mode === 'edit' && sessionId
        ? await api.sessions.update(sessionId, payload)
        : await api.sessions.create(payload)
      // 写入成功后清除凭证；刷新失败不能诱使用户再次 POST 创建重复会话。
      clearSecrets()
      let refreshError = ''
      try { await refreshSessions() } catch (error) {
        if (error instanceof ApiError && error.status === 401) return
        refreshError = errorMessage(error)
      }
      useWorkspace.setState((state) => ({ sessions: [...state.sessions.filter((item) => item.id !== session.id), session] }))
      if (connectionTarget) openTab(session)
      submitRef.current({ ...draft, secret: '', keyPassword: '', proxy: { ...draft.proxy, password: '' }, jump: draft.jump ? { ...draft.jump, password: '', privateKey: '' } : undefined, connectionTarget })
      cancelRef.current()
      setToast(refreshError ? t("会话已保存；列表刷新失败：{error}", { error: refreshError }) : t("会话已保存"))
    } catch (error) { setSaveError(errorMessage(error)) }
    finally { savingRef.current = false; setSaving(false) }
  }
  const submit = (event: FormEvent<HTMLFormElement>) => { event.preventDefault(); void connect('tab') }
  if (!open && !isMounted) return toast ? createPortal(<div className="ssh-session-toast" role="status" aria-live="polite" data-testid="session-modal-toast">{toast}</div>, document.body) : <></>
  const formProps = { draft, update }

  return createPortal(
    <div className={`modal-mask${open ? '' : ' is-closing'}`} inert={!open} data-testid="session-modal-mask" style={{ '--modal-origin-x': `${origin?.x ?? 0}px`, '--modal-origin-y': `${origin?.y ?? 0}px` } as React.CSSProperties} onMouseDown={event => { if (event.target === event.currentTarget) cancel() }}>
      <div ref={dialogRef} className="modal modal-card session-modal ssh-session-modal" data-testid="session-modal" role="dialog" aria-modal="true" aria-labelledby="session-modal-title">
        <header className="modal-header">
          <h2 id="session-modal-title">{isSsh ? (mode === 'edit' ? t("编辑SSH会话") : t("新建SSH会话")) : t(protocol === 'telnet' ? '编辑Telnet会话' : protocol === 'serial' ? '编辑串口会话' : '编辑本地会话')}</h2>
          <button className="session-modal-close" type="button" data-testid="session-modal-close" aria-label={t("关闭")} onClick={cancel}><IconClose size={16} /></button>
        </header>
        <form className="modal-body" noValidate onSubmit={submit}>
          <div className="set-up-wrapper">
            <div className="set-up-left" role="tablist" aria-label={t("SSH会话配置")}>
              {tabs.filter(item => isSsh || item.id === 'basic').map(item => <button key={item.id} type="button" role="tab" id={`session-tab-${item.id}`} aria-selected={tab === item.id} aria-controls="session-modal-panel" className={`setup-btn${tab === item.id ? ' active' : ''}`} data-testid={item.id === 'advanced' ? 'session-advanced-tab' : `session-modal-tab-${item.id}`} onClick={() => { setTab(item.id); setDropdown(false) }}>{t(item.label)}</button>)}
            </div>
            <div className="set-up-content">
              <div className="ssh-form-panel" id="session-modal-panel" role="tabpanel" aria-labelledby={`session-tab-${tab}`}>
                {tab === 'basic' && (isSsh ? <BasicForm {...formProps} errors={errors} nameInputRef={nameInputRef} savedCredential={initial} /> : <div className="ssh-form-grid" data-testid="session-protocol-fields">
                  <SshField label={t("会话名称")} id="protocol-session-name" required error={errors.name}><input className="session-modal-control" ref={nameInputRef} id="protocol-session-name" data-testid="session-modal-name" value={draft.name} aria-invalid={Boolean(errors.name)} onChange={event => update('name', event.target.value)} /></SshField>
                  <SshField label={t("会话分组")} id="protocol-session-group"><input className="session-modal-control" id="protocol-session-group" data-testid="session-modal-group" value={draft.group} onChange={event => update('group', event.target.value)} /></SshField>
                  {protocol === 'telnet' && <>
                    <SshField label={t("主机地址")} id="protocol-session-host" required error={errors.host}><input className="session-modal-control" id="protocol-session-host" data-testid="session-modal-host" value={draft.host} aria-invalid={Boolean(errors.host)} onChange={event => update('host', event.target.value)} /></SshField>
                    <SshField label={t("端口")} id="protocol-session-port" required error={errors.port}><input className="session-modal-control" id="protocol-session-port" data-testid="session-modal-port" type="number" value={draft.port} aria-invalid={Boolean(errors.port)} onChange={event => update('port', Number(event.target.value))} /></SshField>
                  </>}
                  {protocol === 'serial' && <>
                    <SshField label={t("设备")} id="protocol-session-device" required error={errors.host}><input className="session-modal-control" id="protocol-session-device" data-testid="session-serial-port" value={draft.serialPort} aria-invalid={Boolean(errors.host)} onChange={event => update('serialPort', event.target.value)} /></SshField>
                    <SshField label={t("波特率")} id="protocol-session-baud" required error={errors.port}><input className="session-modal-control" id="protocol-session-baud" data-testid="session-serial-baud" type="number" value={draft.baud} aria-invalid={Boolean(errors.port)} onChange={event => update('baud', Number(event.target.value))} /></SshField>
                  </>}
                  <SshField label={t("终端编码")} id="protocol-session-encoding"><select className="session-modal-control" id="protocol-session-encoding" data-testid="session-modal-encoding" value={draft.encoding} onChange={event => update('encoding', event.target.value)}>{['utf-8', 'gbk', 'gb2312', 'iso-8859-1'].map(value => <option key={value}>{value}</option>)}</select></SshField>
                  <SshField label={t("会话描述")} id="protocol-session-remark" span={24}><textarea className="session-modal-control ssh-description" id="protocol-session-remark" data-testid="session-modal-description" value={draft.remark} onChange={event => update('remark', event.target.value)} /></SshField>
                </div>)}
                {tab === 'forward' && <p data-testid="session-advanced-forward-help">{t("保存后，请从「会话 → 端口转发」管理实际运行的本地转发。远程/动态转发本次不支持。")}</p>}
                {(['advanced', 'proxy', 'preset', 'logger'] as Tab[]).includes(tab) && <AdvancedForm {...formProps} saved={initial} />}
              </div>
              {saveError && <p className="session-modal-error" data-testid="session-modal-error" role="alert">{saveError}</p>}
              {testResult && <p className="session-test-result" data-testid="session-test-result" role="status" aria-live="polite">{testResult}</p>}
              {testError && <p className="session-modal-error session-test-feedback" data-testid="session-test-error" role="alert">{testError}</p>}
              <div className="bottom-btn">
                <button className="session-modal-button session-modal-button-primary" type="button" data-testid="session-modal-test-conn" disabled={testing || saving} aria-busy={testing} onClick={() => { void testConnection() }}>{testing ? t("测试中…") : t("测试连接")}</button>
                <div className="ssh-connect-split" onBlur={event => { if (!event.currentTarget.contains(event.relatedTarget)) setDropdown(false) }}>
                  <button className="session-modal-button session-modal-button-primary ssh-connect-main" type="submit" data-testid="session-modal-submit" disabled={saving || testing} aria-busy={saving}><span data-testid="session-modal-connect">{t("连接")}</span></button>
                  <button className="session-modal-button session-modal-button-primary ssh-connect-arrow" type="button" aria-label={t("连接选项")} aria-haspopup="menu" aria-expanded={dropdown} data-testid="session-modal-connect-dropdown" onClick={() => setDropdown(value => !value)}>▾</button>
                  {dropdown && <div className="ssh-connect-menu" role="menu" aria-label={t("连接方式")}>
                    <button type="button" role="menuitem" data-testid="session-modal-connect-tab" disabled={saving || testing} onClick={() => { void connect('tab') }}>{t("连接")}</button>
                    <button type="button" role="menuitem" data-testid="session-modal-connect-window" disabled={saving || testing} onClick={() => { void connect('window') }}>{t("子窗口打开")}</button>
                  </div>}
                </div>
                <button className="session-modal-button session-modal-button-primary" type="button" data-testid="session-modal-save" disabled={!draft.savedSession || saving || testing} onClick={() => { void connect() }}>{t("保存")}</button>
                <button className="session-modal-button ssh-cancel" type="button" data-testid="session-modal-cancel" onClick={cancel}>{t("取消")}</button>
              </div>
            </div>
          </div>
        </form>
      </div>
      {toast && <div className="ssh-session-toast" role="status" aria-live="polite" data-testid="session-modal-toast">{toast}</div>}
    </div>, document.body,
  )
}
