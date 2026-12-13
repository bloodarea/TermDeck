// SFTP 创建、编辑、重命名、删除、权限及实时属性弹窗。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 仅在请求成功后关闭；删除结果保留供用户确认，失败始终在弹窗内显示。
import { useT } from '../lib/i18n'
import { useEffect, useState } from 'react'
import { TitlebarDialog } from '../components/AboutDialog'
import { errorMessage } from '../lib/api'
import { sftpNameError, useSftpContext } from './sftpStore'
import type { SftpDialogRequest, SftpEntry } from './sftpStore'
import '../styles/sftp-menu.css'
const titles = { 'new-folder': '新建文件夹', 'new-file': '新建文件', rename: '重命名', delete: '删除', perms: '修改权限', properties: '属性', edit: '编辑文本（最多 1MB）' }
function DialogContent({ request, open }: { request: SftpDialogRequest; open: boolean }) {
  const t = useT()
  const useSftpStore = useSftpContext()
  const { kind, side, entry } = request
  const close = useSftpStore((state) => state.closeDialog)
  const entries = useSftpStore((state) => side === 'local' ? state.localEntries : state.remoteEntries)
  const [name, setName] = useState(kind === 'rename' ? entry?.name ?? '' : '')
  const [perms, setPerms] = useState(/^[0-7]{3,4}$/.test(entry?.perms ?? '') ? entry!.perms.slice(-3) : '755')
  const [recursive, setRecursive] = useState(false)
  const [content, setContent] = useState('')
  const [property, setProperty] = useState<SftpEntry | null>(null)
  const [busy, setBusy] = useState(false)
  const [loaded, setLoaded] = useState(kind !== 'edit' && kind !== 'properties')
  const [error, setError] = useState<string | null>(null)
  const [result, setResult] = useState<string | null>(null)
  const isName = kind === 'new-folder' || kind === 'new-file' || kind === 'rename'
  const id = `sftp-dialog-${kind}`
  useEffect(() => {
    if (!open || !entry || (kind !== 'edit' && kind !== 'properties')) return
    let alive = true; setBusy(true); setError(null)
    const state = useSftpStore.getState()
    const operation = kind === 'edit' ? state.read(side, entry.path).then((value) => { if (alive) setContent(value) }) : state.properties(side, entry).then((value) => { if (alive) setProperty(value) })
    operation.then(() => { if (alive) setLoaded(true) }).catch((failure) => { if (alive) setError(errorMessage(failure)) }).finally(() => { if (alive) setBusy(false) })
    return () => { alive = false }
  }, [open, kind, side, entry, useSftpStore])
  const submit = async () => {
    if (!open || busy) return
    const state = useSftpStore.getState()
    if (state.sessionId !== request.sessionId || (side === 'local' ? state.localPath : state.remotePath) !== request.path) { setError(t("当前会话或目录已变化，请关闭后重新操作")); return }
    if (isName) { const validation = sftpNameError(name, entries, kind === 'rename' ? entry?.name : undefined); if (validation) { setError(t(validation)); return } }
    if (kind === 'edit' && new TextEncoder().encode(content).length > 1024 * 1024) { setError(t("文本内容超过 1MB，无法保存")); return }
    setBusy(true); setError(null)
    try {
      if (kind === 'new-folder') await state.createFolder(side, name)
      else if (kind === 'new-file') await state.createFile(side, name)
      else if (entry && kind === 'rename') await state.rename(side, entry.name, name)
      else if (entry && kind === 'delete') { const deleted = await state.remove(side, entry.name, recursive); setResult(t("后端结果：已删除 {count} 项", { count: deleted.deleted })); return }
      else if (entry && kind === 'perms') await state.setPerms(side, entry.name, perms)
      else if (entry && kind === 'edit') await state.write(side, entry.path, content)
      close()
    } catch (failure) { setError(errorMessage(failure)) } finally { setBusy(false) }
  }
  const footer = <>
    <button type="button" className="td-dialog-button" data-testid={`${id}-cancel`} disabled={busy} onClick={close}>{kind === 'properties' || result ? t("关闭") : t("取消")}</button>
    {kind !== 'properties' && !result && <button type="submit" form={`${id}-form`} disabled={busy || !loaded || (isName && !name.trim())} className={`td-dialog-button ${kind === 'delete' ? 'sftp-danger-button' : 'td-dialog-button-primary'}`} data-testid={`${id}-confirm`}>{busy ? t("提交中…") : kind === 'delete' ? t("删除") : kind === 'edit' ? t("保存") : t("确定")}</button>}
  </>
  return <TitlebarDialog open={open} onClose={() => { if (!busy) close() }} id={id} title={t(titles[kind])} footer={footer}>
    <form id={`${id}-form`} className="td-dialog-form sftp-dialog-content" data-sftp-dialog="true" aria-busy={busy} onSubmit={(event) => { event.preventDefault(); void submit() }}>
      {isName && <div className="td-dialog-field"><label htmlFor={`${id}-name`}>{kind === 'new-folder' ? t("文件夹名称") : t("文件名称")} <span className="td-dialog-required">{t("（必填）")}</span></label>
        <input id={`${id}-name`} data-testid={`${id}-input`} value={name} required autoFocus disabled={busy} placeholder={kind === 'new-folder' ? t("请输入文件夹名称") : kind === 'new-file' ? t("请输入文件名") : undefined} aria-invalid={!!error} aria-describedby={error ? `${id}-error` : undefined} onChange={(event) => { setName(event.target.value); setError(null) }} />
      </div>}
      {error && <p className="td-dialog-error" data-testid="sftp-dialog-error" id={`${id}-error`} role="alert">{error}</p>}
      {result && <p data-testid="sftp-dialog-result" role="status">{result}</p>}
      {kind === 'delete' && !result && <><p>{t("确定要删除")} <strong>{entry?.name}</strong> {t("吗？此操作不可撤销。")}</p>
        {entry?.type === 'folder' && <label><input type="checkbox" data-testid="sftp-delete-recursive" checked={recursive} disabled={busy} onChange={(event) => setRecursive(event.target.checked)} />{t("递归删除目录及其全部内容")}</label>}</>}
      {kind === 'perms' && <><p>{t("设置文件权限：")}<strong>{entry?.name}</strong></p><div className="sftp-permission-grid">
        {[t("所有者"), t("组"), t("其他")].map((group, groupIndex) => <fieldset key={group} disabled={busy}><legend>{group}</legend>
          {([[t("读"), 4], [t("写"), 2], [t("执行"), 1]] as const).map(([label, bit]) => <label key={bit} className="td-dialog-checkbox"><input type="checkbox" data-testid={`sftp-perms-${groupIndex}-${bit}`} aria-label={`${group}${label}`} checked={(Number(perms[groupIndex]) & bit) !== 0} onChange={() => setPerms((value) => value.split('').map((digit, index) => index === groupIndex ? String(Number(digit) ^ bit) : digit).join(''))} />{label}</label>)}
        </fieldset>)}
      </div><p>{t("八进制权限：")}<output className="sftp-permission-value" data-testid="sftp-perms-octal" aria-live="polite">0{perms}</output></p></>}
      {kind === 'edit' && <><p>{entry?.path}{t("（保存会覆盖原内容）")}</p><textarea data-testid="sftp-dialog-editor" aria-label={t("文件文本内容")} rows={14} value={content} disabled={busy || !loaded} onChange={(event) => setContent(event.target.value)} style={{ width: '100%' }} /></>}
      {kind === 'properties' && (busy ? <p role="status">{t("读取属性中…")}</p> : property && <dl className="sftp-properties"><dt>{t("名称")}</dt><dd>{property.name}</dd><dt>{t("位置")}</dt><dd>{side === 'local' ? t("本地") : t("远程")} {property.path}</dd><dt>{t("类型")}</dt><dd>{property.type === 'folder' ? t("文件夹") : t("文件")}</dd><dt>{t("大小")}</dt><dd>{property.size.toLocaleString()} {t("字节")}</dd><dt>{t("修改时间")}</dt><dd>{property.modified || '—'}</dd><dt>{t("权限")}</dt><dd>{property.perms}</dd><dt>{t("所有者 / 组")}</dt><dd>{property.owner || '—'} / {property.group || '—'}</dd></dl>)}
    </form>
  </TitlebarDialog>
}
export default function SftpDialogs() {
  const useSftpStore = useSftpContext()
  const request = useSftpStore((state) => state.dialog)
  const [lastRequest, setLastRequest] = useState(request)
  useEffect(() => { if (request) setLastRequest(request) }, [request])
  const displayed = request ?? lastRequest
  return displayed ? <DialogContent key={displayed.id} request={displayed} open={!!request} /> : null
}
