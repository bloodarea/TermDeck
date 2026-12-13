// SSH 代理配置：启用状态与代理连接参数。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：代理密码只保留内存，由父级统一清除。
import { SshField, SshSwitch } from './BasicForm'
import type { SessionFormProps } from './SessionModal'
export default function ProxyForm({ draft, update, savedPassword }: SessionFormProps & { savedPassword?: boolean }) {
  const proxy = draft.proxy
  const change = <K extends keyof typeof proxy>(key: K, value: typeof proxy[K]) => update('proxy', { ...proxy, [key]: value })
  return <div className="ssh-form-grid" data-testid="session-modal-proxy-form">
    <SshField label="使用代理" id="session-modal-proxy-enabled" span={24}><SshSwitch id="session-modal-proxy-enabled" label="使用代理" checked={proxy.enabled} onChange={value => change('enabled', value)} /></SshField>
    <SshField label="主机地址" id="session-modal-proxy-host"><input id="session-modal-proxy-host" data-testid="session-modal-proxy-host" className="session-modal-control" value={proxy.host} disabled={!proxy.enabled} onChange={event => change('host', event.target.value)} /></SshField>
    <SshField label="端口" id="session-modal-proxy-port"><input id="session-modal-proxy-port" data-testid="session-modal-proxy-port" type="number" min={1} max={65535} className="session-modal-control" value={proxy.port} disabled={!proxy.enabled} onChange={event => change('port', event.target.value)} /></SshField>
    <SshField label="类型" id="session-modal-proxy-type"><select id="session-modal-proxy-type" data-testid="session-modal-proxy-type" className="session-modal-control" value={proxy.type} disabled={!proxy.enabled} onChange={event => change('type', event.target.value as typeof proxy.type)}>{(['http', 'socks4', 'socks5'] as const).map(type => <option key={type}>{type}</option>)}</select></SshField>
    <SshField label="用户名" id="session-modal-proxy-user"><input id="session-modal-proxy-user" data-testid="session-modal-proxy-user" className="session-modal-control" value={proxy.user} disabled={!proxy.enabled} onChange={event => change('user', event.target.value)} /></SshField>
    <SshField label="密码" id="session-modal-proxy-password" span={24}><input id="session-modal-proxy-password" data-testid="session-modal-proxy-password" type="password" className="session-modal-control" autoComplete="new-password" placeholder={savedPassword ? '已保存，留空保持不变' : '请输入代理密码'} value={proxy.password} disabled={!proxy.enabled} onChange={event => change('password', event.target.value)} /></SshField>
  </div>
}
