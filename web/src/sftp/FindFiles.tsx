// 在当前站点目录下递归查找，关闭窗口或切换会话时停止请求。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
import { useEffect, useRef, useState } from 'react'
import { errorMessage } from '../lib/api'
import { useT } from '../lib/i18n'
import { sftpApi, type SftpSide } from '../lib/sftp'
import { parentPath, useSftpContext } from './sftpStore'
import { searchTree } from './browse'

export default function FindFiles({ close, navigate }: { close: () => void; navigate: (side: SftpSide, path: string) => void }) {
  const t = useT(), store = useSftpContext()
  const detached = store(s => s.detached)
  const [side, setSide] = useState<SftpSide>(detached ? 'local' : 'remote')
  const root = store(s => side === 'local' ? s.localPath : s.remotePath)
  const [query, setQuery] = useState(''), [busy, setBusy] = useState(false)
  const [result, setResult] = useState<Awaited<ReturnType<typeof searchTree>>>()
  const [error, setError] = useState('')
  const dialog = useRef<HTMLDialogElement>(null), current = useRef<AbortController | null>(null)
  useEffect(() => {
    const node = dialog.current!
    node.showModal()
    return () => { current.current?.abort(); node.close() }
  }, [])
  async function run() {
    const controller = new AbortController()
    current.current = controller
    setBusy(true); setError(''); setResult(undefined)
    const id = store.getState().sessionId
    try {
      const data = await searchTree(root, query, async path => (await sftpApi.list(side, id, path, controller.signal)).entries ?? [], controller.signal)
      if (!controller.signal.aborted) setResult(data)
    } catch (e) { if (!controller.signal.aborted) setError(errorMessage(e)) }
    finally { setBusy(false) }
  }
  return <dialog ref={dialog} className="sf-find" data-testid="sftp-find" aria-label={t('搜索文件')} onCancel={close}>
    <header>{t('搜索文件')}<button data-testid="sftp-find-close" aria-label={t('关闭')} onClick={close}>×</button></header>
    <form onSubmit={e => { e.preventDefault(); if (!busy && query.trim()) void run() }}>
      <select data-testid="sftp-find-side" aria-label={t('站点')} disabled={busy} value={side} onChange={e => { setSide(e.target.value as SftpSide); setResult(undefined); setError('') }}>
        <option value="local">{t('本地站点')}</option><option disabled={detached} value="remote">{t('远程站点')}</option>
      </select>
      <input autoFocus data-testid="sftp-find-name" disabled={busy} placeholder={t('文件名包含')} value={query} onChange={e => { setQuery(e.target.value); setResult(undefined) }} />
      {busy ? <button type="button" data-testid="sftp-find-stop" onClick={() => current.current?.abort()}>{t('停止')}</button> : <button data-testid="sftp-find-submit" disabled={!query.trim()}>{t('搜索')}</button>}
    </form>
    <p role="status">{root} · {busy ? t('搜索中…') : error || (result ? t('找到 {n} 项，跳过 {k} 个目录', { n: result.hits.length, k: result.skipped }) : t('包含子目录'))} {result?.limited && t('已达到搜索上限')}</p>
    <div>{result?.hits.map((item, i) => <button key={item.path} data-testid={`sftp-find-hit-${i}`} title={t('打开所在目录')} onClick={() => { navigate(side, item.isDir ? item.path : parentPath(item.path)); close() }}>{item.path}</button>)}</div>
  </dialog>
}
