// 用户偏好：同源后端读取/局部保存，服务端结果是唯一持久化来源。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 仅允许契约键；锁屏与凭据绝不进入请求、store 或浏览器存储。
import { create } from 'zustand'
import { request, errorMessage } from './api'

export interface Preferences {
  theme: 'dark' | 'light'
  colorScheme: string
  terminalFontFamily: string
  terminalFontSize: number
  lineHeight: number
  scrollback: number
  copyOnSelect: boolean
  rightClickPaste: boolean
  terminalType: string
  language: string
  logRetentionDays: number
  defaultEncoding: string
  enhancedDownload: boolean
  sftpUploadAuto: boolean
  sftpDownloadAuto: boolean
  sftpUploadKiB: number
  sftpDownloadKiB: number
  sftpDownloadConnections: number
  closePrompt: boolean
}
export const defaultPreferences: Readonly<Preferences> = Object.freeze({
  theme: 'dark', colorScheme: 'dark', terminalFontFamily: 'Consolas', terminalFontSize: 14,
  // 终端右键直接粘贴（SSH 客户端习惯）；关闭后右键交还给浏览器默认菜单。
  lineHeight: 1, scrollback: 3000, copyOnSelect: true, rightClickPaste: true,
  terminalType: 'xterm-256color', language: 'zh-CN', logRetentionDays: 30,
  defaultEncoding: 'utf-8', enhancedDownload: false, closePrompt: false,
  sftpUploadAuto: true, sftpDownloadAuto: true, sftpUploadKiB: 1024, sftpDownloadKiB: 2048, sftpDownloadConnections: 4,
})
const record = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value)

/** Whitelist reconstruction (not object spreading) strips lockPassword and all unknown keys. */
export function sanitizePreferences(value: unknown): Partial<Preferences> {
  if (!record(value)) throw new Error('偏好数据格式无效')
  const patch: Record<string, unknown> = {}
  for (const key of Object.keys(defaultPreferences) as (keyof Preferences)[]) {
    if (!Object.hasOwn(value, key)) continue
    const item = value[key]
    if (typeof item !== typeof defaultPreferences[key]) throw new Error(`偏好 ${key} 的类型无效`)
    if (typeof item === 'string' && (!item.trim() || [...item].length > 256 || /[\u0000-\u001f\u007f]/.test(item))) throw new Error(`偏好 ${key} 的内容无效`)
    patch[key] = item
  }
  if (patch.language !== undefined && patch.language !== 'zh-CN' && patch.language !== 'en-US') throw new Error('界面语言仅支持 zh-CN / en-US')
  if (patch.theme !== undefined && patch.theme !== 'dark' && patch.theme !== 'light') throw new Error('主题必须为深色或浅色')
  const range = (key: keyof Preferences, min: number, max: number, integer: boolean, label: string) => {
    const value = patch[key]
    if (value !== undefined && (typeof value !== 'number' || !Number.isFinite(value) || value < min || value > max || (integer && !Number.isInteger(value)))) throw new Error(`${label}必须在 ${min}–${max} 之间${integer ? '，且为整数' : ''}`)
  }
  range('terminalFontSize', 12, 24, true, '字号')
  range('scrollback', 1000, 100000, true, '回滚行数')
  range('sftpUploadKiB', 32, 2048, true, '上传写入窗口（KiB）')
  range('sftpDownloadKiB', 32, 2048, true, '下载分块大小（KiB）')
  range('sftpDownloadConnections', 1, 64, true, '下载连接数')
  range('lineHeight', 1, 3, false, '行高')
  range('logRetentionDays', 0, 3650, true, '日志保留天数')
  return patch as Partial<Preferences>
}
function fromResponse(body: { preferences: unknown }): Preferences {
  if (!record(body) || !record(body.preferences)) throw new Error('服务器返回了无效的偏好数据')
  return { ...defaultPreferences, ...sanitizePreferences(body.preferences) }
}
interface PreferenceState {
  preferences: Preferences
  loaded: boolean
  loading: boolean
  saving: boolean
  loadError: string
  saveError: string
  load: (force?: boolean) => Promise<Preferences>
  save: (patch: Partial<Preferences>) => Promise<Preferences>
}
let pendingLoad: Promise<Preferences> | undefined
let pendingSave: Promise<Preferences> | undefined
// publish 只同步偏好数据本身，不碰界面主题：明/暗由用户在本机决定（lib/theme.ts），
// 服务端 theme 字段仅作记录，读取时应用它会让「打开设置」变成一次静默换主题。
const publish = (preferences: Preferences) => {
  usePreferences.setState({ preferences })
}
export const usePreferences = create<PreferenceState>((set, get) => ({
  preferences: { ...defaultPreferences }, loaded: false, loading: false, saving: false, loadError: '', saveError: '',
  load: (force = false) => {
    if (pendingSave) return pendingSave.then(() => get().load(force), () => get().load(force))
    if (pendingLoad) return pendingLoad
    if (get().loaded && !force) return Promise.resolve(get().preferences)
    set({ loading: true, loadError: '' })
    pendingLoad = (async () => {
      try {
        const preferences = fromResponse(await request<{ preferences: unknown }>('/api/preferences', { method: 'GET' }))
        publish(preferences)
        set({ loaded: true })
        return preferences
      } catch (error) {
        const preferences = { ...defaultPreferences }
        publish(preferences)
        set({ loaded: true, loadError: `读取设置失败，已使用默认值：${errorMessage(error)}` })
        return preferences
      } finally { set({ loading: false }); pendingLoad = undefined }
    })()
    return pendingLoad
  },
  save: (value) => {
    if (get().saving) return Promise.reject(new Error('正在保存设置，请稍候'))
    set({ saving: true, saveError: '' })
    const operation = (async () => {
      try {
        // A late GET must not overwrite the authoritative PUT result.
        if (pendingLoad) await pendingLoad
        const preferences = sanitizePreferences(value)
        const result = fromResponse(await request<{ preferences: unknown }>('/api/preferences', { method: 'PUT', body: JSON.stringify({ preferences }) }))
        publish(result)
        set({ loaded: true, loadError: '' })
        return result
      } catch (error) {
        set({ saveError: `保存设置失败：${errorMessage(error)}` })
        throw error
      } finally { set({ saving: false }) }
    })()
    pendingSave = operation
    // Cleanup also runs for validation errors thrown before the first await.
    void operation.then(() => { pendingSave = undefined }, () => { pendingSave = undefined })
    return operation
  },
}))
