// 参数化上传与下载，显式填写传输方向和源、目标路径。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 只读预览后才创建目录，修改参数即废弃清单，禁止跨会话提交；浮层统一复用 TitlebarDialog。
import { useEffect, useRef, useState } from 'react'
import { errorMessage, request } from '../lib/api'
import { useT } from '../lib/i18n'
import { formatBytes1024 } from '../lib/bytes'
import { sftpApi } from '../lib/sftp'
import { TitlebarDialog } from '../components/AboutDialog'
import { useModalOrigin, type ModalOrigin } from '../lib/modalOrigin'
import { useSftpContext } from './sftpStore'
import type { TransferQueue } from './useTransferQueue'
import { displayLocal, relativeLocal } from './browse'
import { prepareDrop } from './dropModel'
import { remoteParameter, uploadIndex, type PlanItem } from './agentTransfer'
import ToolIcon from './ToolIcon'
import './agent-transfer.css'

type Preview = Awaited<ReturnType<typeof prepareDrop>>
function plan(sessionId: string, path: string, signal: AbortSignal) {
  return request<{ root: string; items: PlanItem[] }>('/api/local/upload-plan', { method: 'POST', body: JSON.stringify({ sessionId, path }), signal })
}
function ParameterDialog({ queue, open, close, origin }: { queue: TransferQueue; open: boolean; close: () => void; origin: ModalOrigin }) {
  const t = useT(), store = useSftpContext()
  const [upload, setUpload] = useState(true)
  const [path, setPath] = useState(''), [root, setRoot] = useState('')
  const [target, setTarget] = useState<string>()
  const [remotePath, setRemotePath] = useState('/')
  const [localPath, setLocalPath] = useState('.')
  const [sessionId, setSessionId] = useState('')
  const [preview, setPreview] = useState<Preview>()
  const [busy, setBusy] = useState(false), [error, setError] = useState('')
  const input = useRef<HTMLInputElement>(null)
  const controller = useRef<AbortController | null>(null)
  const destination = target ?? (upload ? remotePath : displayLocal(root, localPath))
  useEffect(() => {
    const abort = new AbortController()
    controller.current = abort
    if (!open) return () => abort.abort()
    const state = store.getState()
    setSessionId(state.sessionId)
    setRemotePath(state.remotePath)
    setLocalPath(state.localPath)
    setUpload(true)
    setPath(''); setTarget(undefined); setPreview(undefined); setError(''); setBusy(false); setRoot('')
    void plan(state.sessionId, '', abort.signal).then(data => { if (!abort.signal.aborted) setRoot(data.root) })
      .catch(cause => { if (!abort.signal.aborted) setError(errorMessage(cause)) })
    const unsubscribe = store.subscribe(next => { if (next.sessionId !== state.sessionId || next.detached) abort.abort() })
    const frame = requestAnimationFrame(() => input.current?.focus())
    return () => { cancelAnimationFrame(frame); unsubscribe(); abort.abort() }
  }, [open, store])
  function invalidate() { setPreview(undefined); setError('') }
  async function submit() {
    const signal = controller.current?.signal
    if (busy || !path.trim() || !destination.trim() || !root || !sessionId || !signal || signal.aborted) return
    setBusy(true); setError('')
    try {
      if (!preview) {
        const local = upload ? uploadIndex((await plan(sessionId, path.trim(), signal)).items) : undefined
        const source = local?.source ?? remoteParameter(remotePath, path)
        const result = await prepareDrop({ sessionId, side: upload ? 'local' : 'remote', paths: [source] }, {
          sessionId, signal,
          remotePath: upload ? remoteParameter(remotePath, destination) : remotePath,
          localPath: upload ? localPath : relativeLocal(root, destination.trim()),
          list: async (side, dir) => side === 'local' && local ? local.list(dir) : (await sftpApi.list(side, sessionId, dir, signal)).entries ?? [],
          mkdir: async () => { throw new Error('预览期间禁止创建目录') },
        }, true)
        if (!signal.aborted) setPreview(result)
        return
      }
      for (const folder of preview.folders) {
        signal.throwIfAborted()
        await sftpApi.mkdir(preview.side, sessionId, folder)
      }
      signal.throwIfAborted()
      if (preview.sources.length) {
        queue.enqueueSources(preview.sources)
        store.setState({ transferPanelOpen: true })
      }
      void store.getState().refresh(preview.side)
      close()
    } catch (cause) { if (!signal.aborted) { setPreview(undefined); setError(errorMessage(cause)) } }
    finally { if (!signal.aborted) setBusy(false) }
  }
  const paths = preview && [...preview.folders, ...preview.sources.map(file => upload ? file.remotePath : file.localPath)]
  const action = <button type="submit" form="sftp-parameter-form" className="td-dialog-button td-dialog-button-primary"
    data-testid={preview ? 'sftp-path-confirm' : 'sftp-path-preview'} disabled={busy || !root || !path.trim() || !destination.trim()}>
    {t(busy ? '处理中…' : preview ? upload ? '确认上传' : '确认下载' : '预览')}
  </button>
  return <TitlebarDialog open={open} onClose={() => { if (!busy) close() }} id="sftp-path-dialog" title={t('参数化操作')} footer={action} origin={origin}>
    <div className="sf-agent-switch" role="tablist" aria-label={t('参数化操作')}>
      {[true, false].map(up => <button type="button" key={String(up)} role="tab" aria-selected={up === upload} disabled={busy}
        className={`td-dialog-button${up === upload ? ' is-active' : ''}`} data-testid={up ? 'sftp-upload-by-path' : 'sftp-download-by-path'} onClick={() => {
          if (up !== upload) { setUpload(up); setPath(''); setTarget(undefined); invalidate(); input.current?.focus() }
        }}>{t(up ? '参数化上传' : '参数化下载')}</button>)}
    </div>
    <form id="sftp-parameter-form" className="td-dialog-form sf-agent-form" onSubmit={event => { event.preventDefault(); void submit() }}>
      <div className="td-dialog-field">
        <input ref={input} autoFocus aria-label={t('源文件或文件夹')} data-testid={upload ? 'sftp-upload-path' : 'sftp-download-path'}
          placeholder={t(upload ? '本地数据目录内的源文件或文件夹路径：{path}' : '远程绝对路径或当前目录下的相对路径', { path: root })}
          title={upload ? root : remotePath} disabled={busy} value={path} onChange={event => { setPath(event.target.value); invalidate() }} />
      </div>
      <div className="td-dialog-field">
        <input aria-label={t('目标文件夹')} data-testid="sftp-path-target" placeholder={t(upload ? '远端目标文件夹路径' : '本地数据目录内的目标文件夹路径')}
          disabled={busy} value={destination} onChange={event => { setTarget(event.target.value); invalidate() }} />
      </div>
    </form>
    {error && <p className="td-dialog-error sf-agent-error" role="alert" data-testid="sftp-path-error">{error}</p>}
    {preview && paths && <div className="sf-agent-preview">
      <p data-testid="sftp-path-summary" role="status">{t('{files} 个文件和 {dirs} 个目录。大小总计 {bytes}', { files: preview.sources.length, dirs: preview.folders.length, bytes: formatBytes1024(preview.sources.reduce((n, x) => n + x.size, 0)) })}</p>
      <div>{paths.slice(0, 100).map((p, i) => <div key={p}>{upload ? p : displayLocal(root, p)}{i < preview.folders.length ? (upload || !root.includes('\\') ? '/' : '\\') : ''}</div>)}{paths.length > 100 && t('仅显示前 100 项')}</div>
    </div>}
  </TitlebarDialog>
}

export default function ParameterButton({ queue, disabled }: { queue: TransferQueue; disabled: boolean }) {
  const t = useT(), [open, setOpen] = useState(false)
  const { origin, capture } = useModalOrigin()
  return <>
    <button type="button" data-testid="sftp-tool-agent" aria-haspopup="dialog" aria-label={t('参数化操作')} title={t('参数化操作')} disabled={disabled} onClick={event => { capture(event); setOpen(true) }}>
      <ToolIcon name="parameter" />
    </button>
    <ParameterDialog queue={queue} open={open} close={() => setOpen(false)} origin={origin} />
  </>
}
