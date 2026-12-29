// SFTP 本地、远程文件与空白区的右键菜单。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 传输使用打开菜单时的选区快照，交给双栏共享队列。其他文件操作只作用于右键行。
import { useT } from '../lib/i18n'
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { useSftpContext } from './sftpStore'
import type { SftpEntry, SftpSide, SftpDialogKind } from './sftpStore'
import type { SftpTransferHandler } from './SftpPane'
import '../styles/sftp-menu.css'

export interface SftpContextMenuProps {
  side: SftpSide
  entry: SftpEntry | null
  selection: SftpEntry[]
  onTransfer?: SftpTransferHandler
  x: number
  y: number
  onClose: () => void
  onOpen?: (entry: SftpEntry) => void
  onRefresh?: () => void
  onError?: (error: unknown) => void
}

export default function SftpContextMenu({ side, entry, selection, onTransfer, x, y, onClose, onOpen, onRefresh, onError }: SftpContextMenuProps) {
  const t = useT()
  const useSftpStore = useSftpContext()
  const menu = useRef<HTMLDivElement>(null)
  const [position, setPosition] = useState({ x, y })
  const clipboard = useSftpStore((state) => state.clipboard)
  const closeRef = useRef(onClose)
  closeRef.current = onClose
  useLayoutEffect(() => {
    const bounds = menu.current?.getBoundingClientRect()
    if (bounds) setPosition({ x: Math.max(0, Math.min(x, window.innerWidth - bounds.width)), y: Math.max(0, Math.min(y, window.innerHeight - bounds.height)) })
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null
    menu.current?.querySelector<HTMLButtonElement>('button:not(:disabled)')?.focus()
    return () => { if (previous?.isConnected && (!document.activeElement || document.activeElement === document.body || menu.current?.contains(document.activeElement))) previous.focus() }
  }, [x, y])
  useEffect(() => {
    const outside = (event: PointerEvent) => { if (event.target instanceof Node && !menu.current?.contains(event.target)) closeRef.current() }
    const keydown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' || event.key === 'Tab') { closeRef.current(); return }
      if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return
      event.preventDefault()
      const buttons = Array.from(menu.current?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)') ?? [])
      const index = buttons.indexOf(document.activeElement as HTMLButtonElement)
      const next = event.key === 'Home' ? 0 : event.key === 'End' ? buttons.length - 1 : (index + (event.key === 'ArrowDown' ? 1 : -1) + buttons.length) % buttons.length
      buttons[next]?.focus()
    }
    const dismiss = () => closeRef.current()
    document.addEventListener('pointerdown', outside)
    document.addEventListener('keydown', keydown)
    window.addEventListener('resize', dismiss)
    return () => { document.removeEventListener('pointerdown', outside); document.removeEventListener('keydown', keydown); window.removeEventListener('resize', dismiss) }
  }, [])
  const dialog = (kind: SftpDialogKind) => useSftpStore.getState().openDialog(kind, side, entry)
  const parent = entry?.name === '..'
  const transferLabel = t(side === 'local' ? '上传到远程' : '下载到本地') + (selection.length > 1 ? ` (${selection.length})` : '')
  const actions: { id: string; text: string; run: () => void | Promise<void>; disabled?: boolean; separator?: boolean; danger?: boolean }[] = [
    ...(entry ? [{ id: 'open', text: t("打开"), run: () => onOpen?.(entry) }] : []),
    { id: 'new-folder', text: t("新建文件夹"), run: () => dialog('new-folder'), separator: !!entry },
    { id: 'new-file', text: t("新建文件"), run: () => dialog('new-file') },
    ...(entry ? [
      { id: 'transfer', text: transferLabel, run: () => onTransfer?.(side, selection), disabled: parent || !selection.length || !onTransfer, separator: true },
      { id: 'copy', text: t("复制"), run: () => useSftpStore.getState().copy(side, entry), disabled: parent },
      { id: 'rename', text: t("重命名"), run: () => dialog('rename'), disabled: parent, separator: true },
      { id: 'delete', text: t("删除"), run: () => dialog('delete'), disabled: parent, danger: true },
      { id: 'perms', text: t("修改权限"), run: () => dialog('perms'), disabled: parent },
    ] : [{ id: 'paste', text: t("粘贴"), run: () => useSftpStore.getState().paste(side), disabled: !clipboard, separator: true }]),
    { id: 'refresh', text: t("刷新"), run: () => onRefresh?.(), separator: true },
    ...(entry ? [{ id: 'properties', text: t("属性"), run: () => dialog('properties') }] : []),
  ]
  return createPortal(<div className="sftp-context-menu" ref={menu} role="menu" aria-label={t(side === 'local' ? '本地文件操作' : '远程文件操作')}
    data-testid="sftp-context-menu" style={{ left: position.x, top: position.y }} onContextMenu={(event) => event.preventDefault()}>
    {actions.map((action) => <div key={action.id}>
      {action.separator && <div className="sftp-menu-separator" role="separator" />}
      <button type="button" role="menuitem" disabled={action.disabled} className={action.danger ? 'sftp-menu-danger' : undefined}
        data-testid={`sftp-ctx-${action.id}`} onClick={() => { onClose(); Promise.resolve().then(action.run).catch((error) => onError?.(error)) }}>{action.text}</button>
    </div>)}
  </div>, document.body)
}
