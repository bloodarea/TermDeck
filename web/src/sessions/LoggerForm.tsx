// SSH 日志配置：记录开关、写入方式及文件参数。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：这里只编辑配置，不访问本地文件系统，也不记录凭证。
import { SshField } from './BasicForm'
import type { SessionFormProps } from './SessionModal'
export default function LoggerForm({ draft, update }: SessionFormProps) {
  return <div className="ssh-form-grid" data-testid="session-modal-logger-form">
    <SshField label="日志开关" id="session-modal-logger-type"><select id="session-modal-logger-type" className="session-modal-control" data-testid="session-modal-logger-type" value={draft.loggerType} onChange={event => update('loggerType', event.target.value as 'noLogger' | 'logger')}><option value="noLogger">不记录</option><option value="logger">记录</option></select></SshField>
    <SshField label="写入方式" id="session-modal-logger-way"><select id="session-modal-logger-way" className="session-modal-control" data-testid="session-modal-logger-way" value={draft.loggerWay} onChange={event => update('loggerWay', event.target.value as 'cover' | 'append')}><option value="cover">覆盖</option><option value="append">追加</option></select></SshField>
    <SshField label="日志名称" id="session-modal-logger-name" span={24}><input id="session-modal-logger-name" className="session-modal-control" data-testid="session-modal-logger-name" value={draft.loggerName} onChange={event => update('loggerName', event.target.value)} /></SshField>
    <SshField label="日志路径" id="session-modal-logger-path" span={24}><input id="session-modal-logger-path" className="session-modal-control" data-testid="session-modal-logger-path" value={draft.loggerPath} onChange={event => update('loggerPath', event.target.value)} /></SshField>
    <SshField label="单个大小" id="session-modal-logger-size" span={24}><input id="session-modal-logger-size" type="number" min={1} className="session-modal-control" data-testid="session-modal-logger-size" value={draft.loggerSize} onChange={event => update('loggerSize', event.target.value)} /></SshField>
    <SshField label="格式" id="session-modal-logger-format" span={24}><input id="session-modal-logger-format" className="session-modal-control" data-testid="session-modal-logger-format" value={draft.loggerFormat} onChange={event => update('loggerFormat', event.target.value)} /></SshField>
  </div>
}
