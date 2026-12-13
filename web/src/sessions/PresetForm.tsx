// SSH 登录脚本：连接后自动执行命令的编辑器。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：此处仅编辑配置，不在浏览器执行任何脚本。
import type { SessionFormProps } from './SessionModal'
export default function PresetForm({ draft, update }: SessionFormProps) {
  return <div className="ssh-preset" data-testid="session-modal-preset-form">
    <label htmlFor="session-modal-preset-script">登录脚本</label>
    <textarea id="session-modal-preset-script" className="session-modal-control" data-testid="session-modal-preset-script" placeholder="连接成功后自动执行的命令，每行一条" value={draft.presetScript} spellCheck={false} onChange={event => update('presetScript', event.target.value)} />
    <p className="ssh-form-hint">连接成功后按行依次执行以上命令；留空则不执行登录脚本。</p>
  </div>
}
