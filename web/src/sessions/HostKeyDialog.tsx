// SSH 主机密钥确认：显式信任/更换成功后才重试原标签页连接。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：确认接口失败不得重连；只清除当前挑战，不覆盖其他通道的新挑战。
import { useT } from '../lib/i18n'
import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { api, errorMessage } from '../lib/api'
import { useWorkspace } from './store'

type PendingHostKey = NonNullable<ReturnType<typeof useWorkspace.getState>['pendingHostKey']>

function HostKeyConfirmation({ pending }: { pending: PendingHostKey }) {
  const t = useT()
  const setPendingHostKey = useWorkspace((state) => state.setPendingHostKey)
  const retryConnection = useWorkspace((state) => state.retryConnection)
  const [busy, setBusy] = useState(false)
  const busyRef = useRef(false)
  const [error, setError] = useState('')
  const dialog = useRef<HTMLDivElement>(null)
  const cancelButton = useRef<HTMLButtonElement>(null)
  const current = () => useWorkspace.getState().pendingHostKey === pending
  const cancel = () => {
    if (busyRef.current || !current()) return
    // 后端 terminal.state 已将原通道置为 disconnected；取消绝不重发 open。
    setPendingHostKey(null)
  }

  useEffect(() => {
    const previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    const bodyOverflow = document.body.style.overflow
    const rootOverflow = document.documentElement.style.overflow
    document.body.style.overflow = 'hidden'
    document.documentElement.style.overflow = 'hidden'
    cancelButton.current?.focus()
    const keyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') { event.preventDefault(); cancel(); return }
      if (event.key !== 'Tab') return
      const controls = Array.from(dialog.current?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)') ?? [])
      const first = controls[0]
      const last = controls[controls.length - 1]
      if (!first) { event.preventDefault(); dialog.current?.focus(); return }
      if (event.shiftKey && (document.activeElement === first || !dialog.current?.contains(document.activeElement))) { event.preventDefault(); last?.focus() }
      else if (!event.shiftKey && (document.activeElement === last || !dialog.current?.contains(document.activeElement))) { event.preventDefault(); first.focus() }
    }
    document.addEventListener('keydown', keyDown)
    return () => {
      document.removeEventListener('keydown', keyDown)
      document.body.style.overflow = bodyOverflow
      document.documentElement.style.overflow = rootOverflow
      if (previousFocus?.isConnected) previousFocus.focus()
    }
    // 本确认组件按挑战重建；同一挑战内仅 busyRef 变化。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pending])

  const confirm = async () => {
    if (busyRef.current || !current()) return
    busyRef.current = true
    setBusy(true)
    setError('')
    const payload = { host: pending.host, port: pending.port, keyType: pending.keyType, fingerprint: pending.fingerprint }
    try {
      if (pending.changed) await api.sessions.replaceHostKey(pending.sessionId, payload)
      else await api.sessions.trustHostKey(pending.sessionId, payload)
      // 注销、关闭标签或其他通道发来新挑战时，不恢复过期连接。
      if (!current()) return
      retryConnection(pending.tabId)
      if (current()) setPendingHostKey(null)
    } catch (cause) {
      if (current()) setError(errorMessage(cause))
    } finally {
      busyRef.current = false
      setBusy(false)
    }
  }

  return createPortal(
    <div className="modal-mask hostkey-mask" data-testid="hostkey-dialog-mask" onMouseDown={(event) => { if (event.target === event.currentTarget) cancel() }}>
      <div ref={dialog} tabIndex={-1} className="modal modal-card session-modal hostkey-dialog" role="dialog" aria-modal="true" aria-labelledby="hostkey-title" aria-describedby="hostkey-description" aria-busy={busy} data-testid="hostkey-dialog">
        <header className="modal-header">
          <h2 id="hostkey-title" data-testid={pending.changed ? 'hostkey-changed-title' : 'hostkey-title'}>{pending.changed ? t("主机密钥已变化") : t("首次连接该主机")}</h2>
        </header>
        <div className="modal-body hostkey-body">
          <p id="hostkey-description" className={pending.changed ? 'hostkey-warning' : ''}>{pending.changed ? t("主机密钥已变化，可能存在中间人攻击") : t("该主机尚未受信任。请通过可信渠道核对指纹后再连接。")}</p>
          {pending.changed && <p>{t("请先联系管理员确认密钥更换的原因，不认识此变更请取消连接。")}</p>}
          <dl className="hostkey-details">
            <div><dt>{t("主机")}</dt><dd>{pending.host}:{pending.port}</dd></div>
            <div><dt>{t("密钥类型")}</dt><dd>{pending.keyType}</dd></div>
            <div><dt>{t("指纹")}</dt><dd className="hostkey-fingerprint" data-testid="hostkey-fingerprint">{pending.fingerprint}</dd></div>
          </dl>
          {error && <p className="session-modal-error" role="alert" data-testid="hostkey-error">{error}</p>}
          <footer className="session-modal-footer hostkey-actions">
            <button ref={cancelButton} type="button" className="session-modal-button" data-testid="hostkey-cancel" disabled={busy} onClick={cancel}>{t("取消")}</button>
            <button type="button" className={`session-modal-button session-modal-button-primary${pending.changed ? ' hostkey-replace' : ''}`} data-testid="hostkey-trust" disabled={busy} onClick={() => { void confirm() }}>{busy ? t("确认中…") : pending.changed ? t("确认更换并连接") : t("信任并连接")}</button>
          </footer>
        </div>
      </div>
    </div>, document.body,
  )
}

export default function HostKeyDialog() {
  const pendingHostKey = useWorkspace((state) => state.pendingHostKey)
  return pendingHostKey ? <HostKeyConfirmation key={`${pendingHostKey.tabId}:${pendingHostKey.fingerprint}:${pendingHostKey.changed}`} pending={pendingHostKey} /> : null
}
