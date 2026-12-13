// 设置中的备份/恢复：只解析 JSON 数据，恢复前明确模式与凭据丢失提示。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 不恢复凭据；replace 必须二次确认，不自动重试写请求。
import { useRef, useState } from 'react'
import { api, errorMessage, safeOptions, type Backup } from '../lib/api'
import { useWorkspace } from '../sessions/store'
import { usePreferences } from '../lib/preferences'
import { useT } from '../lib/i18n'
import './completion.css'

export function parseBackup(text: string): Backup {
  const value: unknown = JSON.parse(text)
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error('备份文件格式无效')
  const record = value as Record<string, unknown>
  if (record.version !== 1 || !Array.isArray(record.sessions) || !Array.isArray(record.quickCommands) || !record.preferences || typeof record.preferences !== 'object' || Array.isArray(record.preferences)) throw new Error('需要 version:1、sessions、quickCommands 与 preferences')
  return safeOptions(record) as unknown as Backup
}
export default function BackupSettings() {
  const t = useT()
  const [backup, setBackup] = useState<Backup | null>(null)
  const [filename, setFilename] = useState('')
  const [mode, setMode] = useState<'merge' | 'replace'>('merge')
  const [confirm, setConfirm] = useState(false)
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState('')
  const [error, setError] = useState('')
  const operation = useRef(false)
  const fileGeneration = useRef(0)
  const download = async () => {
    if (operation.current) return
    operation.current = true; setBusy(true); setError(''); setMessage('')
    try {
      const blob = await api.backup.download()
      const url = URL.createObjectURL(blob), link = document.createElement('a')
      link.href = url; link.download = 'termdeck-backup.json'; link.click(); URL.revokeObjectURL(url)
      setMessage(t("备份已下载；备份不含凭据"))
    } catch (cause) { setError(errorMessage(cause)) }
    finally { operation.current = false; setBusy(false) }
  }
  const choose = async (file: File) => {
    const generation = ++fileGeneration.current
    setBackup(null); setConfirm(false); setError(''); setMessage(''); setFilename('')
    try {
      if (file.size > 16 * 1024 * 1024) throw new Error('备份文件不能超过 16MB')
      const parsed = parseBackup(await file.text())
      if (generation === fileGeneration.current) { setBackup(parsed); setFilename(file.name) }
    } catch (cause) { if (generation === fileGeneration.current) setError(errorMessage(cause)) }
  }
  const restore = async () => {
    if (!backup || !confirm || operation.current) return
    operation.current = true; setBusy(true); setConfirm(false); setError(''); setMessage('')
    try {
      const result = await api.backup.restore(backup, mode)
      setBackup(null); setFilename('')
      setMessage(t('已恢复 {sessions} 个会话、{commands} 个快捷命令；凭据需重新录入', { sessions: result.restored.sessions, commands: result.restored.quickCommands }))
      try { await useWorkspace.getState().refreshSessions(); await usePreferences.getState().load(true) }
      catch (cause) { setError(t('恢复成功，但刷新失败：{error}', { error: errorMessage(cause) })) }
    } catch (cause) { setError(errorMessage(cause)) }
    finally { operation.current = false; setBusy(false) }
  }
  return <div className="settings-card-stack" data-testid="backup-settings" aria-label={t("备份与恢复")}>
    <section className="settings-card">
      <h4 className="settings-card-title">{t("导出备份")}</h4>
      <p className="settings-card-desc" data-testid="backup-warning">{t("导出当前会话、快捷命令与界面偏好。备份不含凭据，恢复后密码、私钥等需重新录入。")}</p>
      <div className="settings-card-actions">
        <button type="button" className="settings-button settings-button-primary" data-testid="backup-export" disabled={busy} onClick={() => void download()}>{t('导出备份')}</button>
      </div>
    </section>
    <section className="settings-card">
      <h4 className="settings-card-title">{t("从备份文件恢复")}</h4>
      <p className="settings-card-desc">{t("选择一个备份文件，确认恢复模式后写入当前实例。")}</p>
      <div className="settings-card-row">
        <span className="settings-label">{t("备份文件")}</span>
        <span className="settings-file">
          <input type="file" accept=".json" id="backup-file" data-testid="backup-file" disabled={busy} onChange={event => { const file = event.currentTarget.files?.[0]; if (file) void choose(file); event.currentTarget.value = '' }} />
          <label className="settings-button" htmlFor="backup-file">{t('选择文件')}</label>
          <span className="settings-file-name" data-chosen={filename !== ''} data-testid="backup-filename">{filename || t('未选择文件')}</span>
        </span>
      </div>
      <div className="settings-card-row">
        <span className="settings-label">{t("恢复模式")}</span>
        <select className="settings-control" data-testid="backup-mode" disabled={busy} value={mode} onChange={event => { setMode(event.target.value === 'replace' ? 'replace' : 'merge'); setConfirm(false) }}><option value="merge">{t("合并（merge）")}</option><option value="replace">{t("替换（replace，会移除现有数据）")}</option></select>
      </div>
      {confirm && <div className="settings-confirm-card" role="alertdialog" aria-label={t("确认恢复备份")} data-testid="backup-confirmation">
        <p>{t('确认以 {mode} 模式恢复「{filename}」？', { mode, filename })}{mode === 'replace' ? t("将替换现有会话与快捷命令。") : t("将合并备份数据。")}{t('备份不含凭据，恢复后需重新录入。')}</p>
        <div className="settings-card-actions">
          <button type="button" className="settings-button settings-button-primary" data-testid="backup-confirm" disabled={busy} onClick={() => void restore()}>{t("确认恢复")}</button>
          <button type="button" className="settings-button" data-testid="backup-cancel" onClick={() => setConfirm(false)}>{t("取消")}</button>
        </div>
      </div>}
      <div className="settings-card-actions">
        <button type="button" className="settings-button settings-button-primary" data-testid="backup-restore" disabled={!backup || busy} onClick={() => setConfirm(true)}>{t('恢复备份')}</button>
        {busy && <span className="settings-card-hint" role="status">{t("处理中…")}</span>}
      </div>
      {error && <p className="settings-status" data-kind="error" role="alert" data-testid="backup-error">{error}</p>}
      {message && <p className="settings-status" data-kind="ok" role="status" data-testid="backup-result">{message}</p>}
    </section>
  </div>
}
