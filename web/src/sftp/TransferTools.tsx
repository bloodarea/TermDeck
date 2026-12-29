// 工具栏的图标式上传、下载与原生文件选择和远程选中项保存。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 选择器必须在点击事件内直接打开，不能先等待网络请求；按钮只显示图标和提示。
import { useRef, useState } from 'react'
import type { SftpEntry } from './sftpStore'
import { useT } from '../lib/i18n'
import { errorMessage } from '../lib/api'
import ToolIcon from './ToolIcon'

type Props = {
  disabled: boolean; local: SftpEntry[]; remote: SftpEntry[]
  upload: (files: File[]) => Promise<void>
  uploadSelected: (entries: SftpEntry[]) => Promise<void>
  download: (entries: SftpEntry[]) => Promise<void>
}
export default function TransferTools({ disabled, local, remote, upload, uploadSelected, download }: Props) {
  const t = useT(), picker = useRef<HTMLInputElement>(null)
  const [busy, setBusy] = useState(false), [error, setError] = useState('')
  async function run(fn: () => Promise<void>) {
    setBusy(true); setError('')
    try { await fn() } catch (e) {
      if (!(e instanceof DOMException && e.name === 'AbortError')) setError(errorMessage(e))
    } finally { setBusy(false) }
  }
  function chooseFiles() { setError(''); picker.current?.click() }
  const label = t(local.length ? '上传选中项' : '选择本机文件…')
  const save = t(remote.length ? '选择保存文件夹' : '请先在远程站点选择文件或文件夹')
  return <div className="sf-pickers" aria-busy={busy}>
    <input hidden type="file" multiple ref={picker} data-testid="sftp-native-files" onChange={e => {
      const files = Array.from(e.currentTarget.files ?? []); e.currentTarget.value = ''
      if (files.length) void run(() => upload(files))
    }} />
    <button type="button" data-testid="sftp-tool-upload" title={label} aria-label={label} disabled={disabled || busy}
      onClick={() => local.length ? void run(() => uploadSelected(local)) : chooseFiles()}><ToolIcon name="upload"/></button>
    <button type="button" data-testid="sftp-tool-download" title={save} aria-label={save} disabled={disabled || busy || !remote.length}
      onClick={() => void run(() => download(remote))}><ToolIcon name="download"/></button>
    {error && <div role="alert" className="sf-picker-error">{error}<button data-testid="sftp-picker-error-close" aria-label={t('关闭')} onClick={() => setError('')}>×</button></div>}
  </div>
}
