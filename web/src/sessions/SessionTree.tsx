// 会话树：按分组显示会话、折叠与组内拖拽。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 拖拽仅通知父组件调用服务端同组排序；本组件不保留会话副本。
import { useT } from '../lib/i18n'
import { useEffect, useRef, useState } from 'react'
import type { CSSProperties, MouseEvent, ReactNode } from 'react'
import type { SessionSummary } from '../lib/api'
import { IconCaretRight, IconDesktop, IconFolder } from '../icons'

interface SessionTreeProps {
  renderGroupActions?: (group: string) => ReactNode
  sessions: SessionSummary[]
  collapsed: Set<string>
  activeSessionId?: string
  onToggle: (group: string) => void
  onOpen: (session: SessionSummary) => void
  onContextMenu: (event: MouseEvent<HTMLButtonElement>, session: SessionSummary) => void
  onReorder: (source: string, target: string) => void
  editing?: { sessionId: string; name: string }
  onRenameChange: (name: string) => void
  onRenameConfirm: () => void
  onRenameCancel: () => void
  iconColors: Record<string, string>
  reconnectStatuses: Record<string, string>
}

export default function SessionTree({ renderGroupActions, sessions, collapsed, activeSessionId, onToggle, onOpen, onContextMenu, onReorder, editing, onRenameChange, onRenameConfirm, onRenameCancel, iconColors, reconnectStatuses }: SessionTreeProps) {
  const t = useT()
  const renameInput = useRef<HTMLInputElement>(null)
  useEffect(() => { renameInput.current?.focus(); renameInput.current?.select() }, [editing?.sessionId])
  const [draggedId, setDraggedId] = useState<string | null>(null)
  const [targetId, setTargetId] = useState<string | null>(null)
  const groups = new Map<string, SessionSummary[]>()
  for (const session of sessions) {
    const group = session.group || '默认'
    groups.set(group, [...(groups.get(group) ?? []), session])
  }
  const canDrop = (target: SessionSummary) => {
    const source = sessions.find((session) => session.id === draggedId)
    return source && source.id !== target.id && source.group === target.group
  }
  const finishDrag = () => { setDraggedId(null); setTargetId(null) }

  return <div className="session-tree" data-testid="session-tree">
    {[...groups].map(([group, items]) => <section className="conversation-group" data-testid={`session-group-${group}`} key={group}>
      {/* 分组标题行：左侧折叠箭头 + 文件夹 + 名称，右侧计数与「悬浮才出现的 ⋯ / ＋」。
          悬浮操作常驻 DOM 但默认不可见，:focus-within 时同样显示，键盘可达。 */}
      <div className="conversation-group-head" data-testid={`session-group-head-${group}`}>
        <button type="button" className="toggleBtn-wrapper" data-testid={`session-group-toggle-${group}`}
          aria-expanded={!collapsed.has(group)} onClick={() => onToggle(group)}
          // 分组标题吃掉右键，避免落到侧栏空白菜单上
          onContextMenu={(event) => event.stopPropagation()}>
          <IconCaretRight className={`group-caret${collapsed.has(group) ? '' : ' is-expanded'}`} />
          <IconFolder className="group-icon" />
          <span className="group-name">{group}</span>
          <span className="group-meta"><span className="group-count">{items.length}</span></span>
        </button>
        {renderGroupActions?.(group)}
      </div>
      <div className={`inner-wrapper${collapsed.has(group) ? ' is-collapsed' : ''}`} data-testid={`session-group-items-${group}`} aria-hidden={collapsed.has(group)}>
        <div className="inner-list">
        {items.map((session) => editing?.sessionId === session.id ? <div key={session.id} className="session-item session-menu-editing" data-testid={`session-item-${session.id}`}>
          <span className="session-text"><IconDesktop className="session-type-icon" style={{ color: iconColors[session.id] ?? 'var(--text-secondary)' }} />
            <input ref={renameInput} className="session-menu-rename-input" data-testid="session-rename-input" aria-label={t("会话名称")} value={editing.name}
              onChange={(event) => onRenameChange(event.target.value)} onBlur={onRenameCancel}
              onKeyDown={(event) => { if (event.key === 'Enter') { event.preventDefault(); onRenameConfirm() } else if (event.key === 'Escape') { event.preventDefault(); onRenameCancel() } }} />
          </span>
        </div> : <button type="button" key={session.id} draggable
          className={`session-item${session.id === activeSessionId ? ' is-active' : ''}${session.id === draggedId ? ' is-dragging' : ''}${session.id === targetId ? ' is-drop-target' : ''}`}
          style={{ '--session-icon-color': 'var(--text-secondary)' } as CSSProperties}
          data-testid={`session-item-${session.id}`} aria-current={session.id === activeSessionId ? 'true' : undefined}
          title={`${session.user}@${session.host}:${session.port}`} onClick={() => onOpen(session)}
          onContextMenu={(event) => onContextMenu(event, session)}
          onDragStart={(event) => { setDraggedId(session.id); event.dataTransfer.effectAllowed = 'move'; event.dataTransfer.setData('text/plain', session.id) }}
          onDragOver={(event) => { if (canDrop(session)) { event.preventDefault(); event.dataTransfer.dropEffect = 'move'; setTargetId(session.id) } }}
          onDragLeave={() => setTargetId(null)}
          onDrop={(event) => { event.preventDefault(); if (draggedId && canDrop(session)) onReorder(draggedId, session.id); finishDrag() }}
          onDragEnd={finishDrag}>
          <span className="session-text"><IconDesktop className="session-type-icon" style={{ color: iconColors[session.id] ?? 'var(--text-secondary)' }} /><span className="session-name">{session.name}</span>
            {reconnectStatuses[session.id] && <span className="session-menu-reconnect-status" data-testid="session-reconnect-status" role="status">{reconnectStatuses[session.id]}</span>}
          </span>
        </button>)}
        </div>
      </div>
    </section>)}
  </div>
}
