// SSH 端口转发：可添加、编辑与删除的本地/远程/动态规则。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：规则由父级持有，切换标签不得丢失；动态转发不需要目标地址。
import type { ForwardRule, SessionFormProps } from './SessionModal'
export default function ForwardForm({ draft, update }: SessionFormProps) {
  const change = (id: number, patch: Partial<ForwardRule>) => update('forwards', draft.forwards.map(rule => rule.id === id ? { ...rule, ...patch } : rule))
  return <div className="ssh-forward" data-testid="session-modal-forward-form">
    <div className="ssh-forward-list" aria-label="端口转发列表">
      {!draft.forwards.length && <p className="ssh-empty" data-testid="session-modal-forward-empty">暂无端口转发</p>}
      {draft.forwards.map(rule => <div className="ssh-forward-rule" key={rule.id} data-testid={`session-modal-forward-row-${rule.id}`}>
        <label>类型<select className="session-modal-control" aria-label="转发类型" data-testid={`session-modal-forward-type-${rule.id}`} value={rule.type} onChange={event => change(rule.id, { type: event.target.value as ForwardRule['type'] })}><option value="local">本地</option><option value="remote">远程</option><option value="dynamic">动态</option></select></label>
        <label>本地端口<input className="session-modal-control" aria-label="本地端口" data-testid={`session-modal-forward-local-${rule.id}`} type="number" min={1} max={65535} value={rule.localPort} onChange={event => change(rule.id, { localPort: event.target.value })} /></label>
        <label>目标地址<input className="session-modal-control" aria-label="目标地址" data-testid={`session-modal-forward-host-${rule.id}`} value={rule.targetHost} disabled={rule.type === 'dynamic'} onChange={event => change(rule.id, { targetHost: event.target.value })} /></label>
        <label>目标端口<input className="session-modal-control" aria-label="目标端口" data-testid={`session-modal-forward-port-${rule.id}`} type="number" min={1} max={65535} value={rule.targetPort} disabled={rule.type === 'dynamic'} onChange={event => change(rule.id, { targetPort: event.target.value })} /></label>
        <button type="button" className="ssh-delete" data-testid={`session-modal-forward-delete-${rule.id}`} aria-label="删除转发规则" onClick={() => update('forwards', draft.forwards.filter(item => item.id !== rule.id))}>删除</button>
      </div>)}
    </div>
    <button className="session-modal-button" type="button" data-testid="session-modal-forward-add" onClick={() => update('forwards', [...draft.forwards, { id: Math.max(0, ...draft.forwards.map(rule => rule.id)) + 1, type: 'local', localPort: '', targetHost: '', targetPort: '' }])}>添加</button>
  </div>
}
