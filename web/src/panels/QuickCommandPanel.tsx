// 快捷命令模态框：REST 列表与管理员 CRUD，命令发送复用当前活动终端。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 不乐观伪造保存成功；删除必须确认，失败显示服务端原始可读错误。
import { useEffect, useId, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import type { KeyboardEvent } from 'react'
import '../styles/quick-command-panel.css'
import './completion.css'
import { api, errorMessage } from '../lib/api'
import { quickCommandsAPI, sendQuickCommand, type QuickCommand } from '../lib/quickCommands'
import { useWorkspace } from '../sessions/store'
import { useT } from '../lib/i18n'

type QuickCommandPanelProps = { open: boolean; onClose: () => void }
type Command = QuickCommand
type Draft = { name: string; content: string }
const emptyDraft: Draft = { name: '', content: '' }

export default function QuickCommandPanel({ open, onClose }: QuickCommandPanelProps) {
  const t = useT()
  const [isMounted, setIsMounted] = useState(open)
  // Keep the portal alive for CSS exit transitions; reopening cancels stale removal.
  useEffect(() => {
    if (open) { setIsMounted(true); return }
    const duration = getComputedStyle(document.documentElement).getPropertyValue('--duration-modal-out').trim()
    const parsedDuration = Number.parseFloat(duration)
    const delay = Number.isFinite(parsedDuration) ? parsedDuration * (duration.endsWith('ms') ? 1 : 1000) : 150
    const timer = window.setTimeout(() => setIsMounted(false), delay)
    return () => window.clearTimeout(timer)
  }, [open])

  const [commands, setCommands] = useState<Command[]>([])
  const [draft, setDraft] = useState<Draft>(emptyDraft)
  const [editingId, setEditingId] = useState<string | null>(null)
  const [deletingId, setDeletingId] = useState<string | null>(null)
  const [admin, setAdmin] = useState(false)
  const [loading, setLoading] = useState(false)
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState('')
  const [failure, setFailure] = useState('')
  const operation = useRef(false)
  const loadGeneration = useRef(0)
  const [search, setSearch] = useState('')
  const [showNames, setShowNames] = useState(true)
  const [errors, setErrors] = useState({ name: '', content: '' })
  const dialogRef = useRef<HTMLDivElement>(null)
  const nameRef = useRef<HTMLInputElement>(null)
  const closeRef = useRef(onClose)
  const id = useId()
  const formId = `${id}-form`

  useEffect(() => {
    const generation = ++loadGeneration.current
    if (!open) return
    const controller = new AbortController()
    setCommands([]); setLoading(true); setFailure(''); setMessage(''); setAdmin(false)
    setDraft(emptyDraft); setEditingId(null); setDeletingId(null)
    quickCommandsAPI.list(controller.signal).then(({ commands }) => {
      if (!controller.signal.aborted && generation === loadGeneration.current) setCommands(commands)
    }).catch((error) => {
      if (!controller.signal.aborted && generation === loadGeneration.current) setFailure(errorMessage(error))
    }).finally(() => { if (!controller.signal.aborted && generation === loadGeneration.current) setLoading(false) })
    api.auth.me().then(({ user }) => {
      if (!controller.signal.aborted && generation === loadGeneration.current) setAdmin(user.role === 'admin')
    }).catch((error) => { if (!controller.signal.aborted) setFailure(errorMessage(error)) })
    return () => controller.abort()
  }, [open])

  useEffect(() => { closeRef.current = onClose }, [onClose])
  useEffect(() => {
    if (!open) return
    const previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    const previousOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    nameRef.current?.focus()
    const handleEscape = (event: globalThis.KeyboardEvent) => {
      if (event.key === 'Escape' && !event.isComposing) {
        event.preventDefault()
        event.stopPropagation()
        closeRef.current()
      }
    }
    document.addEventListener('keydown', handleEscape, true)
    return () => {
      document.body.style.overflow = previousOverflow
      document.removeEventListener('keydown', handleEscape, true)
      if (previousFocus?.isConnected) previousFocus.focus()
    }
  }, [open])

  const trapFocus = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key !== 'Tab') return
    const controls = dialogRef.current?.querySelectorAll<HTMLElement>(
      'button:not(:disabled), input:not(:disabled), textarea:not(:disabled), [tabindex="0"]',
    )
    if (!controls?.length) return
    const first = controls[0]
    const last = controls[controls.length - 1]
    if (event.shiftKey && document.activeElement === first) {
      event.preventDefault()
      last.focus()
    } else if (!event.shiftKey && document.activeElement === last) {
      event.preventDefault()
      first.focus()
    }
  }

  const save = async () => {
    if (!admin || operation.current || loading) return
    const name = draft.name.trim()
    const nextErrors = {
      name: name ? '' : t("请输入快捷命令名称"),
      content: draft.content.trim() ? '' : t("请输入快捷命令"),
    }
    setErrors(nextErrors)
    if (nextErrors.name || nextErrors.content) return
    const existing = commands.find((command) => command.id === editingId)
    const values = { name, command: draft.content, group: existing?.group ?? '', sortOrder: existing?.sortOrder ?? 0 }
    operation.current = true; setBusy(true); setFailure(''); setMessage('')
    const generation = loadGeneration.current
    try {
      const { command } = editingId === null ? await quickCommandsAPI.create(values) : await quickCommandsAPI.update(editingId, values)
      if (generation !== loadGeneration.current) return
      setCommands((current) => [...current.filter((item) => item.id !== command.id), command]
        .sort((a, b) => a.group.localeCompare(b.group) || a.sortOrder - b.sortOrder))
      setDraft(emptyDraft); setEditingId(null); setDeletingId(null); setSearch('')
      setMessage(t("快捷命令已保存")); nameRef.current?.focus()
    } catch (error) { if (generation === loadGeneration.current) setFailure(errorMessage(error)) }
    finally { operation.current = false; setBusy(false) }
  }
  const select = (command: Command) => {
    if (operation.current) return
    setDraft({ name: command.name, content: command.command })
    setEditingId(command.id)
    setDeletingId(null)
    setErrors({ name: '', content: '' })
    nameRef.current?.focus()
  }
  const remove = async (commandId: string) => {
    if (!admin || operation.current || deletingId !== commandId) return
    operation.current = true; setBusy(true); setFailure(''); setMessage('')
    const generation = loadGeneration.current
    try {
      await quickCommandsAPI.remove(commandId)
      if (generation !== loadGeneration.current) return
      setCommands((current) => current.filter((command) => command.id !== commandId))
      setDeletingId(null); setMessage(t("快捷命令已删除"))
      if (editingId === commandId) { setEditingId(null); setDraft(emptyDraft); setErrors({ name: '', content: '' }) }
    } catch (error) { if (generation === loadGeneration.current) setFailure(errorMessage(error)) }
    finally { operation.current = false; setBusy(false) }
  }
  const send = (command: Command) => {
    const sent = sendQuickCommand(command.command, useWorkspace.getState())
    setFailure(sent ? '' : t("请先连接终端，命令未发送"))
    setMessage(sent ? t("命令已发送（执行结果见终端）") : '')
  }
  const query = search.trim().toLocaleLowerCase()
  const matches = commands.filter((command) => command.name.toLocaleLowerCase().includes(query))

  if (!open && !isMounted) return null
  return createPortal(
    <div inert={!open} className={`quick-command-mask${open ? '' : ' is-closing'}`} onClick={(event) => { if (event.target === event.currentTarget) onClose() }}>
      <div className="quick-command-modal" role="dialog" aria-modal="true" aria-labelledby={`${id}-title`}
        data-testid="quick-command-panel" ref={dialogRef} onKeyDown={trapFocus}>
        <div className="quick-command-content">
          <header className="quick-command-header">
            <h2 id={`${id}-title`}>{t('快捷命令')}</h2>
            <div className="quick-command-header-actions">
              <button type="button" data-testid="batch-open" onClick={() => { onClose(); window.dispatchEvent(new Event('termdeck:batch-commands')) }}>{t('批量命令')}</button>
              <button type="button" className="quick-command-close" aria-label={t("关闭快捷命令")} data-testid="quick-command-close" onClick={onClose}>
                <svg viewBox="0 0 16 16" aria-hidden="true"><path d="m3 3 10 10M13 3 3 13" /></svg>
              </button>
            </div>
          </header>
          {failure && <p className="quick-command-error" data-testid="quick-command-error" role="alert">{failure}</p>}
          {message && <p data-testid="quick-command-notice" role="status">{message}</p>}
          {!admin && <p role="status">{t("仅管理员可新建、编辑或删除；已保存命令可发送至终端。")}</p>}
          <div className="quick-command-columns">
            <form id={formId} className="quick-command-editor" noValidate onSubmit={(event) => { event.preventDefault(); save() }}>
              <div className="quick-command-editor-heading">
                <h3>{editingId ? t("编辑命令") : t("新建命令")}</h3>
                <button type="button" data-testid="quick-command-new" disabled={!admin || busy} onClick={() => { setEditingId(null); setDraft(emptyDraft); setErrors({ name: '', content: '' }); setDeletingId(null) }}>{t("新建")}</button>
              </div>
              <input ref={nameRef} className="quick-command-input" aria-label={t("快捷命令名称")} placeholder={t("请输入快捷命令名称")}
                data-testid="quick-command-name" disabled={!admin || busy} value={draft.name} aria-invalid={!!errors.name}
                aria-describedby={errors.name ? `${id}-name-error` : undefined}
                onChange={(event) => { setDraft({ ...draft, name: event.target.value }); setErrors({ ...errors, name: '' }) }} />
              {errors.name && <p className="quick-command-error" id={`${id}-name-error`} role="alert">{errors.name}</p>}
              <textarea className="quick-command-textarea" aria-label={t("快捷命令内容")} placeholder={t("请输入快捷命令")}
                data-testid="quick-command-body" disabled={!admin || busy} value={draft.content} aria-invalid={!!errors.content}
                aria-describedby={errors.content ? `${id}-body-error` : undefined} spellCheck={false}
                onChange={(event) => { setDraft({ ...draft, content: event.target.value }); setErrors({ ...errors, content: '' }) }} />
              {errors.content && <p className="quick-command-error" id={`${id}-body-error`} role="alert">{errors.content}</p>}
              <footer className="quick-command-editor-footer">
                <button type="submit" form={formId} className="quick-command-save" data-testid="quick-command-save" disabled={!admin || busy || loading}>{busy ? t("保存中…") : t("保存 »")}</button>
              </footer>
            </form>
            <section className="quick-command-library" aria-label={t("命令列表")}>
              <div className="quick-command-list-header">
                <h3>{t("命令列表")}</h3>
                <label className="quick-command-mode">{t("名称")}
                  <button type="button" role="switch" aria-label={t("显示命令名称")} aria-checked={showNames}
                    className="quick-command-switch" data-testid="quick-command-toggle-mode" onClick={() => setShowNames((current) => !current)}>
                    <span />
                  </button>
                </label>
              </div>
              <div className="quick-command-search-field">
                <svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="6.5" cy="6.5" r="4.5" /><path d="m10 10 4 4" /></svg>
                <input type="search" aria-label={t("搜索快捷命令名称")} placeholder={t("搜索快捷命令名称")} data-testid="quick-command-search"
                  value={search} onChange={(event) => setSearch(event.target.value)} />
              </div>
              <ul className="quick-command-list" data-testid="quick-command-list" aria-label={t("已保存快捷命令")}>
                {matches.length === 0 && <li className="quick-command-empty" role="status" data-testid="quick-command-empty">
                  {loading ? t("正在加载快捷命令…") : failure && commands.length === 0 ? t("快捷命令加载失败") : commands.length === 0 ? t("暂无快捷命令") : t("无匹配快捷命令")}
                </li>}
                {matches.map((command) => <li className="quick-command-row" key={command.id}>
                  <div className="quick-command-row-main">
                    <button type="button" className="quick-command-item" data-testid={`quick-command-item-${command.id}`}
                      aria-label={t('编辑 {name}', { name: command.name })} aria-pressed={editingId === command.id} title={showNames ? command.name : command.command}
                      onClick={() => select(command)}>{showNames ? command.name : command.command}</button>
                    <button type="button" data-testid={`quick-command-send-${command.id}`} aria-label={t('发送 {name}', { name: command.name })} onClick={() => send(command)}>{t('发送')}</button>
                    <button type="button" className="quick-command-delete" disabled={!admin || busy} aria-label={t('删除 {name}', { name: command.name })}
                      data-testid={`quick-command-delete-${command.id}`} onClick={() => setDeletingId(command.id)}>{t("删除")}</button>
                  </div>
                  {deletingId === command.id && <div className="quick-command-confirm" role="group" aria-label={t('确认删除 {name}', { name: command.name })}>
                    <span>{t('确认删除「{name}」？', { name: command.name })}</span>
                    <button type="button" data-testid={`quick-command-delete-cancel-${command.id}`} onClick={() => setDeletingId(null)}>{t("取消")}</button>
                    <button type="button" data-testid={`quick-command-delete-confirm-${command.id}`} disabled={busy} onClick={() => { void remove(command.id) }}>{t("确认删除")}</button>
                  </div>}
                </li>)}
              </ul>
            </section>
          </div>
        </div>
      </div>
    </div>, document.body,
  )
}
