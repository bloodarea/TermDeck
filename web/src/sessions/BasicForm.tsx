// SSH 基础配置：八行 24 栅格、三态认证与保存开关。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：认证切换由父级清空凭证；隐藏保存密码时不代表允许持久化明文。
import { useT } from '../lib/i18n'
import { useRef, useState } from 'react'
import type { ReactNode, RefObject } from 'react'
import type { FieldErrors, SessionFormProps } from './SessionModal'
import { IconSearch } from '../icons'
import type { SessionSummary } from '../lib/api'

export function SshField({ label, id, required, error, children, span = 12 }: { label: string; id: string; required?: boolean; error?: string; children: ReactNode; span?: number }) {
  return <div className={`ssh-field ssh-span-${span}`}>
    <label htmlFor={id}>{required && <span className="ssh-required" aria-hidden="true">*</span>}{label}:</label>
    <div className="ssh-field-content">{children}{error && <p className="session-modal-error" id={`${id}-error`}>{error}</p>}</div>
  </div>
}
export function SshSwitch({ id, checked, onChange, label }: { id: string; checked: boolean; onChange: (checked: boolean) => void; label: string }) {
  return <button id={id} type="button" role="switch" aria-checked={checked} aria-label={label} className="ssh-switch" data-testid={id} onClick={() => onChange(!checked)}><span /></button>
}

export default function BasicForm({ draft, update, errors, nameInputRef, savedCredential }: SessionFormProps & { errors: FieldErrors; nameInputRef: RefObject<HTMLInputElement | null>; savedCredential?: Partial<SessionSummary> }) {
  const t = useT()
  const keyFileRef = useRef<HTMLInputElement>(null)
  const [visible, setVisible] = useState(false)
  const errorProps = (key: keyof FieldErrors) => ({ 'aria-invalid': Boolean(errors[key]), 'aria-describedby': errors[key] ? `session-modal-${key}-input-error` : undefined })
  return <div className="ssh-form-grid" data-testid="session-modal-basic-form">
    <SshField label={t("会话名称")} id="session-modal-name-input" required error={errors.name}>
      <input ref={nameInputRef} id="session-modal-name-input" className="session-modal-control" data-testid="session-modal-name" value={draft.name} autoComplete="off" {...errorProps('name')} onChange={event => update('name', event.target.value)} />
    </SshField>
    <SshField label={t("会话分组")} id="session-modal-group-input"><input id="session-modal-group-input" className="session-modal-control" data-testid="session-modal-group" placeholder={t("默认")} value={draft.group} onChange={event => update('group', event.target.value)} /></SshField>
    <SshField label={t("主机地址")} id="session-modal-host-input" required error={errors.host}><input id="session-modal-host-input" className="session-modal-control" data-testid="session-modal-host" autoComplete="off" value={draft.host} {...errorProps('host')} onChange={event => update('host', event.target.value)} /></SshField>
    <SshField label={t("端口")} id="session-modal-port-input" required error={errors.port}><input id="session-modal-port-input" type="number" min={1} max={65535} className="session-modal-control" data-testid="session-modal-port" placeholder="22" value={draft.port || ''} {...errorProps('port')} onChange={event => update('port', event.target.value === '' ? 0 : Number(event.target.value))} /></SshField>
    <SshField label={t("用户名")} id="session-modal-user-input" required error={errors.user}><input id="session-modal-user-input" className="session-modal-control" data-testid="session-modal-user" autoComplete="username" value={draft.user} {...errorProps('user')} onChange={event => update('user', event.target.value)} /></SshField>
    <SshField label={t("终端编码")} id="session-modal-encoding" required><select id="session-modal-encoding" className="session-modal-control" data-testid="session-modal-encoding" value={draft.encoding} onChange={event => update('encoding', event.target.value)}>{['utf-8', 'gbk', 'gb2312', 'iso-8859-1'].map(value => <option key={value}>{value}</option>)}</select></SshField>
    <SshField label={t("认证方式")} id="session-modal-auth" span={24}>
      <div className="ssh-auth-options" id="session-modal-auth" role="radiogroup" aria-label={t("认证方式")}>
        {([{ value: 'password', label: t("密码"), id: 'password' }, { value: 'privatekey', label: t("密钥"), id: 'key' }, { value: 'interactive', label: t("交互式"), id: 'interactive' }] as const).map(item => <label key={item.value} className={`ssh-radio-button${draft.authType === item.value ? ' selected' : ''}`}><input type="radio" name="ssh-auth" checked={draft.authType === item.value} data-testid={`session-modal-auth-${item.id}`} onChange={() => { setVisible(false); update('authType', item.value) }} /><span>{t(item.label)}</span></label>)}
      </div>
    </SshField>
    <SshField label={draft.authType === 'privatekey' ? t("密钥") : t("密码")} id="session-modal-secret-input" span={24}>
      {draft.authType === 'privatekey' ? <div className="ssh-key-fields"><div className="ssh-key-input-wrap"><textarea id="session-modal-secret-input" className="session-modal-control ssh-key-input" data-testid="session-modal-secret" placeholder={savedCredential?.hasPrivateKey ? t("已保存密钥，留空保持不变") : t("请输入密钥字符串")} autoComplete="off" spellCheck={false} value={draft.secret} onChange={event => update('secret', event.target.value)} /><button type="button" className="ssh-key-browse" data-testid="session-modal-key-browse" title={t("浏览密钥文件")} aria-label={t("浏览密钥文件")} onClick={() => keyFileRef.current?.click()}><IconSearch size={16} /></button><input ref={keyFileRef} type="file" className="ssh-key-file-input" data-testid="session-modal-key-file" aria-hidden="true" tabIndex={-1} onChange={event => { const file = event.target.files?.[0]; if (!file) return; const reader = new FileReader(); reader.onload = () => update('secret', String(reader.result ?? '')); reader.readAsText(file); event.target.value = '' }} /></div><input className="session-modal-control" type="password" aria-label={t("密钥密码")} data-testid="session-modal-key-password" placeholder={savedCredential?.hasPassphrase ? t("已保存口令，留空保持不变") : t("密钥密码")} autoComplete="new-password" value={draft.keyPassword} onChange={event => update('keyPassword', event.target.value)} /></div>
        : <div className="ssh-password-wrapper"><input id="session-modal-secret-input" className="session-modal-control" type={visible ? 'text' : 'password'} data-testid="session-modal-secret" placeholder={savedCredential?.hasPassword ? t("已保存密码，留空保持不变") : draft.authType === 'interactive' ? t("请输入当前登录账号密码") : t("请输入密码")} autoComplete="new-password" value={draft.secret} onChange={event => update('secret', event.target.value)} />
          {draft.authType === 'password' ? <button type="button" className="ssh-password-eye" aria-label={visible ? t("隐藏密码") : t("显示密码")} aria-pressed={visible} data-testid="session-modal-password-visibility" onClick={() => setVisible(value => !value)}><svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.5"><path d="M2 12s3.5-6 10-6 10 6 10 6-3.5 6-10 6S2 12 2 12Z" /><circle cx="12" cy="12" r="3" />{visible && <path d="m3 3 18 18" />}</svg></button> : <span className="ssh-help" tabIndex={0} aria-label={t("交互式认证会在连接时提示输入密码")}>?<span role="tooltip">{t("交互式认证会在连接时提示输入密码")}</span></span>}
        </div>}
    </SshField>
    <SshField label={t("X11转发")} id="session-modal-x11" span={11}><SshSwitch id="session-modal-x11" label={t("X11转发")} checked={draft.x11} onChange={value => update('x11', value)} /><span>{t("需本机 X server；未安装时连接照常，但无 X 程序可用。")}</span></SshField>
    <SshField label={t("协议版本")} id="session-modal-protocol" span={13}><div id="session-modal-protocol" className="ssh-protocol" role="radiogroup" aria-label={t("协议版本")}>{([{ value: 'auto', label: t("自动") }, { value: 'ipv4', label: 'IPv4' }, { value: 'ipv6', label: 'IPv6' }] as const).map(item => <label key={item.value}><input type="radio" name="ssh-protocol" data-testid={`session-modal-protocol-${item.value}`} checked={draft.protocol === item.value} onChange={() => update('protocol', item.value)} />{t(item.label)}</label>)}</div></SshField>
    <SshField label={t("保存会话")} id="session-modal-saved-session" span={11}><SshSwitch id="session-modal-saved-session" label={t("保存会话")} checked={draft.savedSession} onChange={value => update('savedSession', value)} /></SshField>
    {draft.savedSession ? <SshField label={t("保存密码")} id="session-modal-saved-password" span={11}><SshSwitch id="session-modal-saved-password" label={t("保存密码")} checked={draft.savedPassword} onChange={value => update('savedPassword', value)} /></SshField> : <div className="ssh-span-11" />}
    <SshField label={t("会话描述")} id="session-modal-description" span={24}><textarea id="session-modal-description" className="session-modal-control ssh-description" data-testid="session-modal-description" placeholder={t("请输入会话描述")} value={draft.remark} onChange={event => update('remark', event.target.value)} /></SshField>
  </div>
}
