// 设置居中模态框：编辑草稿，后端回填/确认保存后应用全局偏好。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 锁屏控件禁用且不进入偏好；保留冻结布局与既有 testid。
import { useEffect, useRef, useState } from 'react'
import type { CSSProperties, ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { defaultPreferences, usePreferences } from '../lib/preferences'
import type { Preferences } from '../lib/preferences'
import { palettes } from '../lib/terminalPrefs'
import { useTheme } from '../lib/theme'
import '../styles/settings-panel.css'
import BackupSettings from './BackupSettings'
import { shortcutSpecs } from '../lib/shortcuts'
import { useT } from '../lib/i18n'
import { tdToast } from '../lib/toast'
import { api, errorMessage } from '../lib/api'

// 设置分类：语义归类，顺序与侧栏一致；每一页都压缩到一屏内看完，避免长滚动。
type Category = 'terminal' | 'behavior' | 'connection' | 'interface' | 'security' | 'backup' | 'shortcuts'
const cardTitles: Record<Category, string> = {
  terminal: '终端显示',
  behavior: '操作习惯',
  connection: 'SFTP',
  interface: '外观与语言',
  security: '安全',
  backup: '备份与恢复',
  shortcuts: '快捷键',
}
const categoryHints: Record<Category, string> = {
  terminal: '终端显示：回滚行数、行距与字体，保存后对之后打开的终端生效。',
  behavior: '操作习惯：鼠标快捷操作、下载与关闭时的行为。',
  connection: '自动模式沿用自适应策略。取消勾选可手动调整，保存后对新任务生效。',
  interface: '界面：明暗主题、界面语言与终端配色。',
  security: '这些设置决定凭据如何解锁、以及登录方式；改动建议先确认已备份恢复码。',
  backup: '备份：导出或导入工作区数据；备份不含已保存的凭据。',
  shortcuts: '只读说明：当前版本支持的键盘快捷方式。',
}
const categories: { key: Category; label: string }[] = [
  { key: 'terminal', label: '终端' },
  { key: 'behavior', label: '操作' },
  { key: 'connection', label: '连接' },
  { key: 'interface', label: '界面' },
  { key: 'security', label: '安全' },
  { key: 'backup', label: '备份' },
  { key: 'shortcuts', label: '快捷键' },
]
import type { VaultMode, VaultStatus } from '../lib/api'

type PanelProps = { open: boolean; onClose: () => void; origin?: { x: number; y: number } }

type Settings = {
  sftpUploadAuto: boolean
  sftpDownloadAuto: boolean
  sftpUploadKiB: string
  sftpDownloadKiB: string
  sftpDownloadConnections: string
  scrollback: string
  lineHeight: string
  font: string
  fontSize: string
  terminalType: string
  quickCopy: boolean
  enhancedDownload: boolean
  closePrompt: boolean
  lockScreen: boolean
  lockPassword: string
}

const toSettings = (value: Preferences): Settings => ({
  sftpUploadAuto: value.sftpUploadAuto, sftpDownloadAuto: value.sftpDownloadAuto,
  sftpUploadKiB: String(value.sftpUploadKiB), sftpDownloadKiB: String(value.sftpDownloadKiB),
  sftpDownloadConnections: String(value.sftpDownloadConnections),
  scrollback: String(value.scrollback), lineHeight: String(value.lineHeight),
  font: value.terminalFontFamily, fontSize: String(value.terminalFontSize),
  terminalType: value.terminalType, quickCopy: value.copyOnSelect,
  enhancedDownload: value.enhancedDownload, closePrompt: value.closePrompt,
  lockScreen: false, lockPassword: '',
})
const defaults = toSettings({ ...defaultPreferences })

type SwitchName = 'quickCopy' | 'enhancedDownload' | 'closePrompt' | 'lockScreen'

// Palette selection is a draft until the backend confirms Save.
const paletteKeys = ['black', 'red', 'green', 'yellow', 'blue', 'magenta', 'cyan', 'white', 'brightBlack', 'brightRed'] as const

type PaletteName = typeof palettes[number]['name']
const directorySamples = [
  { name: 'Documents', color: 'blue' }, { name: 'Downloads', color: 'cyan' },
  { name: 'Pictures', color: 'magenta' }, { name: 'Music', color: 'green' },
] as const

export default function SettingsPanel({ open, onClose, origin }: PanelProps) {
  const t = useT()
  const [language, setLanguage] = useState('zh-CN')
  const [oldPassword, setOldPassword] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [passwordSaving, setPasswordSaving] = useState(false)
  const [passwordConfirming, setPasswordConfirming] = useState(false)
  const [passwordResult, setPasswordResult] = useState('')
  const [vaultStatus, setVaultStatus] = useState<VaultStatus | null>(null)
  const [vaultMode, setVaultMode] = useState<VaultMode>('standard')
  const [vaultRecovery, setVaultRecovery] = useState(false)
  const [vaultPassword, setVaultPassword] = useState('')
  const [newVaultPassword, setNewVaultPassword] = useState('')
  const [confirmVaultPassword, setConfirmVaultPassword] = useState('')
  const [vaultConfirming, setVaultConfirming] = useState(false)
  const [vaultSaving, setVaultSaving] = useState(false)
  const [vaultResult, setVaultResult] = useState('')
  const [recoveryCode, setRecoveryCode] = useState('')
  const vaultRequestEpoch = useRef(0)
  useEffect(() => {
    const epoch = ++vaultRequestEpoch.current
    if (!open) { setVaultPassword(''); setRecoveryCode(''); setVaultConfirming(false); setVaultResult(''); return }
    setVaultStatus(null); setRecoveryCode(''); setVaultResult('')
    const current = () => epoch === vaultRequestEpoch.current
    void api.vault.get().then(value => {
      if (!current()) return
      setVaultStatus(value); setVaultMode(value.mode); setVaultRecovery(value.recoveryEnabled)
    }).catch(error => {
      if (!current()) return
      setVaultResult(errorMessage(error) || t('保险库状态读取失败，请重新打开设置'))
    })
  }, [open])
  // 便捷模式没有用户已知的口令：切到标准/严格时改为「设置新口令」。
  const commitVault = async () => {
    if (vaultSaving) return
    if (!adopting && !sameConvenience && !vaultPassword) { setVaultResult(t('请输入当前口令')); return }
    if (adopting) {
      if (newVaultPassword.length < 12) { setVaultResult(t('新口令至少 12 个字符')); return }
      if (newVaultPassword !== confirmVaultPassword) { setVaultResult(t('两次输入的新口令不一致')); return }
    }
    setVaultSaving(true); setVaultResult(''); setRecoveryCode('')
    const epoch = vaultRequestEpoch.current
    try {
      const result = await api.vault.save(
        vaultMode,
        adopting ? '' : vaultPassword,
        vaultRecovery ? (vaultStatus?.recoveryEnabled ? 'keep' : 'generate') : 'off',
        adopting ? { newPassword: newVaultPassword, confirmPassword: confirmVaultPassword } : undefined,
      )
      if (epoch !== vaultRequestEpoch.current) return
      const { recoveryCode: oneTimeCode, warning, ...status } = result
      setVaultStatus(status); setVaultMode(result.mode); setVaultRecovery(result.recoveryEnabled)
      setRecoveryCode(oneTimeCode ?? '')
      setVaultResult(warning === 'strict_recovery_repackage' ? t('原机器 DPAPI 绑定已解除') : warning ? t('严格模式未启用恢复码，换机后不可恢复') : t('保险库保护已更新'))
      setVaultConfirming(false)
    } catch (error) { if (epoch === vaultRequestEpoch.current) setVaultResult(errorMessage(error)) }
    finally { setVaultSaving(false); setVaultPassword(''); setNewVaultPassword(''); setConfirmVaultPassword('') }
  }
  const copyRecovery = async () => {
    try { await navigator.clipboard.writeText(recoveryCode); setVaultResult(t('恢复码已复制，请妥善离线保存')) }
    catch { setVaultResult(t('复制失败，请手动抄写恢复码')) }
  }
  const savePassword = () => {
    if (passwordSaving) return
    if (passwordConfigured === false && newPassword !== confirmPassword) { setPasswordResult(t('两次输入的口令不一致')); return }
    setPasswordResult('')
    const length = Array.from(newPassword).length
    if (passwordConfigured !== false && !oldPassword) { setPasswordResult(t('请输入当前口令')); return }
    if (length < 12) { setPasswordResult(t('新口令须为 12–128 个字符')); return }
    if (passwordConfigured === false) {
      if (length > 128) { setPasswordResult(t('新口令须为 12–128 个字符')); return }
      setPasswordConfirming(true)
      return
    }
    if (length > 128 || newPassword === oldPassword) {
      setPasswordResult(t('新口令须为 12–128 个字符，不能与当前口令相同')); return
    }
    if (newPassword !== confirmPassword) { setPasswordResult(t('两次输入的新口令不一致')); return }
    setPasswordConfirming(true)
  }
  const commitPassword = async () => {
    if (passwordSaving) return
    setPasswordConfirming(false)
    setPasswordSaving(true)
    try {
      if (passwordConfigured === false) {
        await api.auth.setPassword(newPassword)
        setPasswordConfigured(true)
        setOldPassword(''); setNewPassword(''); setConfirmPassword('')
        setPasswordResult(t('口令已设置；下次启动请用它登录'))
        setPasswordConfirming(false)
        window.dispatchEvent(new Event('termdeck:password-updated'))
        return
      }
      const result = await api.auth.changePassword(oldPassword, newPassword)
      setOldPassword(''); setNewPassword(''); setConfirmPassword('')
      setPasswordResult(result?.recoveryInvalidated ? t('密码已更新，原恢复码已失效，请重新生成') : t('密码已更新'))
      setRecoveryCode('')
      if (vaultStatus && result?.recoveryInvalidated) { setVaultStatus({ ...vaultStatus, recoveryEnabled: false }); setVaultRecovery(false) }
      window.dispatchEvent(new Event('termdeck:password-updated'))
    } catch (error) { setPasswordResult(errorMessage(error)) }
    finally { setPasswordSaving(false) }
  }
  useEffect(() => {
    if (!open) { setOldPassword(''); setNewPassword(''); setConfirmPassword(''); setPasswordResult(''); setPasswordConfirming(false) }
  }, [open])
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

  const loading = usePreferences((state) => state.loading)
  const saving = usePreferences((state) => state.saving)
  const loadError = usePreferences((state) => state.loadError)
  // 主题直接读写全局 store：这里是「本机主题」的唯一控件，不能再从服务端偏好回填，
  // 否则打开外观设置就会把界面改回服务端旧值。
  const theme = useTheme((state) => state.theme)
  const setTheme = useTheme((state) => state.setTheme)
  // 设置分类：按语义拆开，让每一页都能一屏看完；搜索框按关键词跨分类检索。
  const [category, setCategory] = useState<Category>('terminal')
  // 一级分页切换：与二级页同一套「模糊推拉」——旧页 160ms 推走并模糊，
  // 新页 220ms 从另一侧推入。方向按标签顺序决定：往右切 → 新页从右进。
  const [pageLeaving, setPageLeaving] = useState(false)
  const [pageDir, setPageDir] = useState<'forward' | 'back'>('forward')
  const pageTimer = useRef<number | null>(null)
  const switchCategory = (next: Category) => {
    if (pageLeaving) return
    const from = categories.findIndex((item) => item.key === category)
    const to = categories.findIndex((item) => item.key === next)
    if (next !== category && from >= 0 && to >= 0) setPageDir(to > from ? 'forward' : 'back')
    setQuery('')
    if (next === category) return
    setPageLeaving(true)
    pageTimer.current = window.setTimeout(() => {
      setCategory(next)
      setPageLeaving(false)
      pageTimer.current = null
    }, 160)
  }
  // 安全页的二级分页：主视图 / 登录口令表单
  const [securitySub, setSecuritySub] = useState<'main' | 'password'>('main')
  // 二级页切换：旧页模糊推走（160ms），换页后新页从另一侧模糊推入（220ms）。
  const [subLeaving, setSubLeaving] = useState(false)
  const [subDir, setSubDir] = useState<'forward' | 'back'>('forward')
  const subTimer = useRef<number | null>(null)
  const switchSecuritySub = (next: 'main' | 'password') => {
    if (next === securitySub || subLeaving) return
    setSubDir(next === 'password' ? 'forward' : 'back')
    setSubLeaving(true)
    subTimer.current = window.setTimeout(() => {
      setSecuritySub(next)
      setSubLeaving(false)
      subTimer.current = null
    }, 160)
  }
  useEffect(() => () => {
    if (subTimer.current !== null) window.clearTimeout(subTimer.current)
    if (pageTimer.current !== null) window.clearTimeout(pageTimer.current)
  }, [])
  const [passwordConfigured, setPasswordConfigured] = useState<boolean | null>(null)
  // 未设置过口令的人才需要「设置新口令」；设过口令的人离开便捷模式仍输当前口令。
  const adopting = vaultStatus?.mode === 'convenience' && vaultMode !== 'convenience' && passwordConfigured === false
  // 便捷模式下用户没有口令：同级保存（例如只勾恢复码）也不需要口令。
  const sameConvenience = vaultStatus?.mode === 'convenience' && vaultMode === 'convenience'

  // 进入「安全」页时读一次口令状态：未设置过不显示旧口令字段，设置过才显示「修改」。
  useEffect(() => {
    if (!open || category !== 'security' || passwordConfigured !== null) return
    let alive = true
    void api.auth.me().then((account) => {
      if (alive) setPasswordConfigured(account.passwordConfigured !== false)
    }).catch(() => { if (alive) setPasswordConfigured(true) })
    return () => { alive = false }
  }, [open, category, passwordConfigured])
  const [query, setQuery] = useState('')
  const [settings, setSettings] = useState<Settings>({ ...defaults })
  const [paletteName, setPaletteName] = useState<PaletteName>(theme === 'light' ? 'light' : 'dark')
  const [colorSearch, setColorSearch] = useState('')
  const [followBackground, setFollowBackground] = useState(true)
  const palette = palettes.find((item) => item.name === paletteName) ?? palettes[0]
  const previewStyle = Object.fromEntries(Object.entries(palette.colors).map(([key, value]) => [`--palette-${key}`, value])) as CSSProperties
  const dialog = useRef<HTMLDivElement>(null)
  const close = useRef(onClose)
  close.current = onClose

  useEffect(() => {
    if (!open || !dialog.current) return
    setCategory('terminal')
    setQuery('')
    setSecuritySub('main')
    setSubLeaving(false)
    setSubDir('forward')
    setPageLeaving(false)
    setPageDir('forward')
    const element = dialog.current
    const previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    const previousOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    const focusable = () => Array.from(element.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled), select:not(:disabled), [tabindex="0"]'))
      .filter((item) => item.getClientRects().length > 0)
    const frame = window.requestAnimationFrame(() => (focusable()[0] ?? element).focus())
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault()
        event.stopPropagation()
        close.current()
      } else if (event.key === 'Tab') {
        const items = focusable()
        const first = items[0] ?? element
        const last = items.at(-1) ?? element
        if (event.shiftKey && (document.activeElement === first || !element.contains(document.activeElement))) {
          event.preventDefault(); last.focus()
        } else if (!event.shiftKey && (document.activeElement === last || !element.contains(document.activeElement))) {
          event.preventDefault(); first.focus()
        }
      }
    }
    document.addEventListener('keydown', onKey, true)
    return () => {
      window.cancelAnimationFrame(frame)
      document.removeEventListener('keydown', onKey, true)
      document.body.style.overflow = previousOverflow
      if (previousFocus?.isConnected) previousFocus.focus()
    }
  }, [open])

  useEffect(() => {
    if (!open) return
    let active = true
    tdToast.dismiss('settings-panel-notice')
    void usePreferences.getState().load(true).then((value) => {
      if (!active) return
      setSettings(toSettings(value)); setLanguage(value.language)
      setPaletteName(palettes.find((item) => item.name === value.colorScheme)?.name ?? value.theme)
    })
    return () => { active = false }
  }, [open])
  // 读取偏好失败：store 只保留错误文案，这里转成右上角提醒（面板本身不内联报错）。
  useEffect(() => {
    if (!open || !loadError) return
    tdToast.error(<span data-testid="settings-panel-notice">{t('读取设置失败：{error}', { error: loadError })}</span>, { id: 'settings-panel-notice' })
  }, [open, loadError, t])

  const save = async () => {
    tdToast.dismiss('settings-panel-notice')
    try {
      // Explicit allowed-key mapping: never spread the form (lockPassword is not a preference).
      const result = await usePreferences.getState().save({
        language, theme: useTheme.getState().theme, colorScheme: paletteName, terminalFontFamily: settings.font,
        terminalFontSize: Number(settings.fontSize), lineHeight: Number(settings.lineHeight),
        scrollback: Number(settings.scrollback), terminalType: settings.terminalType,
        copyOnSelect: settings.quickCopy, enhancedDownload: settings.enhancedDownload,
        closePrompt: settings.closePrompt,
        sftpUploadAuto: settings.sftpUploadAuto, sftpDownloadAuto: settings.sftpDownloadAuto,
        sftpUploadKiB: Number(settings.sftpUploadKiB), sftpDownloadKiB: Number(settings.sftpDownloadKiB),
        sftpDownloadConnections: Number(settings.sftpDownloadConnections),
      })
      setSettings(toSettings(result)); setLanguage(result.language)
      setPaletteName(palettes.find((item) => item.name === result.colorScheme)?.name ?? result.theme)
      tdToast.success(<span data-testid="settings-save-ok">{t("设置已保存并应用（服务器确认）")}</span>, { id: 'settings-panel-notice' })
      onClose()
    } catch (error) { tdToast.error(<span data-testid="settings-save-error">{t('保存设置失败：{error}', { error: error instanceof Error ? error.message : t('请稍后重试') })}</span>, { id: 'settings-panel-notice' }) }
  }

  const update = <K extends keyof Settings>(name: K, value: Settings[K]) => setSettings((current) => ({ ...current, [name]: value }))
  const field = (name: string, label: string, control: ReactNode) => <div className="settings-field" key={name}>
    <label htmlFor={`settings-${name}`}>{t(label)}:</label>{control}
  </div>
  const input = (name: 'scrollback' | 'lineHeight', label: string) => field(name, label,
    <input id={`settings-${name}`} className="settings-control" data-testid={`settings-field-${name}`} disabled={loading || saving} inputMode={name === 'lineHeight' ? 'decimal' : 'numeric'} value={settings[name]} onChange={(event) => update(name, event.target.value)} />)
  const select = (name: 'font' | 'fontSize' | 'terminalType', label: string, options: string[]) => field(name, label,
    <select id={`settings-${name}`} className="settings-control" data-testid={`settings-field-${name}`} disabled={loading || saving} value={settings[name]} onChange={(event) => update(name, event.target.value)}>{(options.includes(settings[name]) ? options : [settings[name], ...options]).map((option) => <option key={option} value={option}>{t(option)}</option>)}</select>)
  const toggle = (name: SwitchName, label: string) => field(name, label,
    <button id={`settings-${name}`} type="button" className="settings-switch" role="switch" aria-checked={settings[name]} aria-label={t(label)} disabled={name === 'lockScreen' || loading || saving} title={name === 'lockScreen' ? t("安全模块接入后启用") : undefined} data-testid={`settings-field-${name}`} onClick={() => update(name, !settings[name])}><span /></button>)


  const transferCard = (upload: boolean) => {
    const auto = upload ? 'sftpUploadAuto' : 'sftpDownloadAuto'
    const size = upload ? 'sftpUploadKiB' : 'sftpDownloadKiB'
    const title = upload ? 'SFTP 上传' : 'SFTP 下载'
    const disabled = loading || saving || settings[auto]
    return <section className="settings-card">
      <h4 className="settings-card-title">{t(title)}
        <label className="settings-transfer-auto"><input type="checkbox" data-testid={`settings-field-${auto}`} aria-label={`${t(title)} ${t('自动')}`} checked={settings[auto]} disabled={loading || saving} onChange={event => update(auto, event.target.checked)} />{t('自动')}</label>
      </h4>
      <div className="settings-card-grid">
        {field(size, upload ? '写入窗口' : '分块大小', <select id={`settings-${size}`} className="settings-control" data-testid={`settings-field-${size}`} disabled={disabled} value={settings[auto] ? '' : settings[size]} onChange={event => update(size, event.target.value)}>
          {settings[auto] ? <option value="">{t('自动')}</option> : [...new Set([32, 64, 128, 256, 512, 1024, 2048, Number(settings[size])])].sort((a, b) => a - b).map(n => <option key={n} value={n}>{n} KiB</option>)}
        </select>)}
        {!upload && field('sftpDownloadConnections', '连接数', <select id="settings-sftpDownloadConnections" className="settings-control" data-testid="settings-field-sftpDownloadConnections" disabled={disabled} value={settings[auto] ? '' : settings.sftpDownloadConnections} onChange={event => update('sftpDownloadConnections', event.target.value)}>
          {settings[auto] ? <option value="">{t('自动')}</option> : Array.from({ length: 64 }, (_, i) => <option key={i} value={i + 1}>{i + 1}</option>)}
        </select>)}
      </div>
      <p className="settings-transfer-note">{t(upload ? '写入窗口限制每次写入的数据量，较小的窗口可降低单次并发请求数。' : '双栏下载的连接数包含主连接，实际数量受会话上限和可用分块数限制。')}</p>
    </section>
  }

  // ---- 设置分类与检索 ----
  // 卡片 = 一个可保存的偏好项；跳转项 = 该分类里是可操作区块（表单/列表），搜索时给入口。
  const cards: Record<Category, { key: string; label: string; keywords: string; node: ReactNode }[]> = {
    terminal: [
      { key: 'scrollback', label: '显示行数', keywords: 'scrollback 回滚 buffer 行数', node: input('scrollback', '显示行数') },
      { key: 'lineHeight', label: '行间距', keywords: 'lineheight 行高', node: input('lineHeight', '行间距') },
      { key: 'font', label: '字体', keywords: 'font 等宽', node: select('font', '字体', ['Consolas', 'Courier New', 'Monaco', '等宽']) },
      { key: 'fontSize', label: '字体大小', keywords: 'fontsize 字号', node: select('fontSize', '字体大小', Array.from({ length: 13 }, (_, index) => String(index + 12))) },
      { key: 'terminalType', label: '终端类型', keywords: 'terminal type xterm vt100 screen', node: select('terminalType', '终端类型', ['xterm-256color', 'xterm', 'vt100', 'screen']) },
    ],
    behavior: [
      { key: 'quickCopy', label: '快捷复制', keywords: 'copy 复制 选中', node: toggle('quickCopy', '快捷复制') },
      { key: 'enhancedDownload', label: '增强下载', keywords: 'download 下载', node: toggle('enhancedDownload', '增强下载') },
      { key: 'closePrompt', label: '关闭提示', keywords: 'close 关闭 确认', node: toggle('closePrompt', '关闭提示') },
    ],
    connection: [],
    interface: [],
    security: [],
    backup: [],
    shortcuts: [],
  }
  const jumps: { key: string; label: string; keywords: string; category: Category }[] = [
    { key: 'connection', label: 'SFTP 上传与下载', keywords: '连接 自动 自适应 手动 分块 窗口 upload download connection automatic', category: 'connection' },
    { key: 'vault', label: '保险库保护模式', keywords: 'vault 保险库 模式 恢复码 备份 key', category: 'security' },
    { key: 'password', label: '账号口令', keywords: 'password 口令 密码 账号', category: 'security' },
    { key: 'lock', label: '开启锁屏', keywords: 'lock 锁屏 屏幕', category: 'security' },
    { key: 'theme', label: '主题与配色', keywords: 'theme 主题 配色 palette 深色 浅色', category: 'interface' },
    { key: 'language', label: '界面语言', keywords: 'language 语言 english 中文', category: 'interface' },
    { key: 'backup', label: '备份与恢复', keywords: 'backup 备份 恢复 导出 导入', category: 'backup' },
    { key: 'shortcuts', label: '快捷键', keywords: 'shortcut 快捷键 组合键', category: 'shortcuts' },
  ]
  const keyword = query.trim().toLowerCase()
  const hit = (item: { label: string; keywords: string }) => item.label.toLowerCase().includes(keyword) || item.keywords.toLowerCase().includes(keyword)
  const allCards = (Object.keys(cards) as Category[]).flatMap((key) => cards[key])
  const matchedCards = keyword === '' ? [] : allCards.filter(hit)
  const matchedJumps = keyword === '' ? [] : jumps.filter(hit)
  return createPortal(<div className="settings-scope">
    {(open || isMounted) && <div inert={!open} className={`settings-modal-wrap${open ? '' : ' is-closing'}`} data-testid="settings-panel-mask" style={{ '--modal-origin-x': `${origin?.x ?? 0}px`, '--modal-origin-y': `${origin?.y ?? 0}px` } as React.CSSProperties} onClick={(event) => { if (event.target === event.currentTarget) onClose() }}>
      <div ref={dialog} className="settings-modal" role="dialog" aria-modal="true" aria-labelledby="settings-title" data-testid="settings-panel" tabIndex={-1}>
        <div className="settings-modal-content">
          <header className="settings-modal-header"><h2 id="settings-title">{t('设置')}</h2></header>
          <button className="settings-modal-close" type="button" aria-label={t("关闭设置")} data-testid="settings-close" onClick={onClose}>×</button>
          <div className="settings-modal-body">
            <nav className="settings-tabs" role="tablist" aria-label={t("设置分类")} aria-orientation="vertical">
              {categories.map((item) => <button key={item.key} id={`settings-tab-${item.key}`} className="settings-tab" type="button" role="tab" aria-selected={!query && category === item.key} aria-controls={`settings-panel-${item.key}`} data-testid={`settings-tab-${item.key}`} onClick={() => switchCategory(item.key)}>{t(item.label)}</button>)}
            </nav>
            <div className="settings-content">
              <div className="settings-search-bar">
                <input id="settings-search" className="settings-control" type="search" autoComplete="off" data-testid="settings-search" aria-label={t("搜索设置项")} placeholder={t("搜索设置项：字体、主题、保险库、备份…")} value={query} onChange={(event) => setQuery(event.target.value)} disabled={loading || saving} />
                {query !== '' && <button type="button" className="settings-search-clear" data-testid="settings-search-clear" onClick={() => setQuery('')}>{t("清除")}</button>}
              </div>
              <div className="settings-form-area">
                {query !== '' ? <div key="search" data-dir={pageDir} className={`settings-search-results settings-push${pageLeaving ? ' is-leaving' : ''}`} data-testid="settings-search-results">
                  {matchedCards.length === 0 && matchedJumps.length === 0
                    ? <p className="settings-search-empty" role="status" data-testid="settings-search-empty">{t("没有匹配的设置项")}</p>
                    : <>
                      {matchedCards.length > 0 && <div className="settings-form-grid">{matchedCards.map((item) => item.node)}</div>}
                      {matchedJumps.length > 0 && <div className="settings-jump-list">{matchedJumps.map((item) => <button key={item.key} type="button" className="settings-jump" data-testid={`settings-jump-${item.key}`} onClick={() => switchCategory(item.category)}>{t(item.label)}<span>{t("前往")} ›</span></button>)}</div>}
                    </>}
                </div> : <div key={category} data-dir={pageDir} id={`settings-panel-${category}`} role="tabpanel" aria-labelledby={`settings-tab-${category}`} data-testid={`settings-panel-${category}`} className={`settings-page settings-push${pageLeaving ? ' is-leaving' : ''}`}>
                  <p className="settings-category-hint" data-testid={`settings-hint-${category}`}>{t(categoryHints[category])}</p>
                  {cards[category].length > 0 && <section className="settings-card">
                    <h4 className="settings-card-title">{t(cardTitles[category])}</h4>
                    <div className="settings-card-grid">{cards[category].map((item) => item.node)}</div>
                  </section>}
                  {category === 'connection' && <>{transferCard(true)}{transferCard(false)}</>}
                  {category === 'interface' && <>
                                        <section className="settings-card settings-card-inline">
                      <h4 className="settings-card-title">{t("外观与语言")}</h4>
                      <span className="settings-sr-only" data-testid="settings-language-coverage">{t("翻译覆盖顶层菜单与主要按钮，以及侧栏、终端状态与工具栏、设置、快捷命令、批量命令、备份、导入结果、日志及主机密钥对话框，SFTP 文件管理与传输任务、SSH/Telnet/串口/本地会话表单及校验提示。保存后生效；用户数据与后端错误消息保留原文。")}</span>
                      <div className="settings-appearance-controls">
                    <div className="settings-appearance-field" data-testid="settings-field-theme">
                      <label htmlFor="settings-theme">{t("主题:")}</label>
                      <select id="settings-theme" className="settings-control" data-testid="settings-theme-select" disabled={loading || saving} value={theme} onChange={(event) => { const nextTheme = event.target.value === 'light' ? 'light' : 'dark'; setTheme(nextTheme); setPaletteName(nextTheme === 'light' ? 'light' : 'dark') }}><option value="dark">{t("黑色")}</option><option value="light">{t("浅色")}</option></select>
                    </div>
                    <div className="settings-appearance-field" data-testid="settings-field-language">
                      <label htmlFor="settings-language">{t("界面语言:")}</label>
                      <select id="settings-language" className="settings-control" data-testid="settings-language" disabled={loading || saving} value={language} onChange={(event) => setLanguage(event.target.value)}><option value="zh-CN">简体中文</option><option value="en-US">English</option></select>
                    </div>
                    <div className="settings-appearance-field" data-testid="settings-field-searchColor">
                      <label htmlFor="settings-searchColor">{t("搜索配色:")}</label>
                      <input id="settings-searchColor" className="settings-control" data-testid="settings-color-search" placeholder={t("请输入配色名称")} value={colorSearch} onChange={(event) => setColorSearch(event.target.value)} />
                    </div>
                  </div>
                    </section>
                    <section className="settings-card settings-card-appearance">
                      <h4 className="settings-card-title">{t("终端配色")}</h4>
                      <div className="settings-appearance">
                      
                  <section className="settings-preview-card" data-testid="settings-preview-card" style={previewStyle} aria-label={t('{scheme} 配色预览', { scheme: palette.name })}>
                    <div className="settings-preview-heading">
                      <span title={palette.name}>{t("当前使用:")} <strong>{palette.name}</strong></span>
                  <div className="settings-theme-opra"><button type="button" className="settings-add-color" aria-label={t("新增配色")} data-testid="settings-add-color" onClick={() => tdToast.info(<span data-testid="settings-panel-notice">{t("暂不支持新增自定义配色")}</span>, { id: 'settings-panel-notice' })}>+</button></div>
                    </div>
                    <div className="settings-palette-swatches" aria-label={t("配色色块")}>
                      {[...paletteKeys, ...paletteKeys].map((key, index) => <span key={`${key}-${index}`} className="settings-palette-swatch" title={`${key}: ${palette.colors[key]}`} style={{ background: `var(--palette-${key})` }} />)}
                    </div>
                    <div className="settings-terminal-preview" data-testid="settings-terminal-preview" aria-label={t("终端配色预览")} style={{ background: followBackground ? 'var(--palette-background)' : 'var(--terminal-bg)' }}>
                      <div><span className="settings-ink-blue">lee</span>@<span className="settings-ink-green">doe-pc</span>$ <span className="settings-ink-blue">ls</span></div>
                      {directorySamples.map((directory) => <div key={directory.name}>-rwxr-xr-x 1 <span className="settings-ink-red">root</span> <span className={`settings-ink-${directory.color}`}>{directory.name}</span></div>)}
                    </div>
                    <div className="settings-background-follow">
                      <span>{t("背景色跟随主题")}</span>
                      <button type="button" className="settings-switch" role="switch" aria-checked={followBackground} aria-label={t("背景色跟随主题")} data-testid="settings-background-follow" title={t("仅配色预览生效，不保存")} aria-description={t("仅配色预览生效，不保存")} onClick={() => setFollowBackground((value) => !value)}><span /></button>
                    </div>
                  </section>
                  <div className="settings-theme-list" data-testid="settings-theme-list" aria-label={t("内置配色")}>
                    {palettes.map((item, index) => item.name.toLowerCase().includes(colorSearch.trim().toLowerCase()) && <button key={item.name} type="button" className="settings-theme-row" data-testid={`settings-theme-row-${index}`} disabled={loading || saving} aria-pressed={paletteName === item.name} onClick={() => setPaletteName(item.name)}>
                      <span className="settings-theme-name">{item.name}</span>
                      <span className="settings-theme-tags"><span className="settings-theme-tag">{t("系统")}</span>{paletteName === item.name && <span className="settings-theme-tag settings-theme-tag-active">{t("使用中")}</span>}</span>
                      <span className="settings-palette-dots" aria-hidden="true">{paletteKeys.map((key) => <span key={key} style={{ '--settings-dot-color': item.colors[key] } as CSSProperties} />)}</span>
                    </button>)}
                    {!palettes.some((item) => item.name.toLowerCase().includes(colorSearch.trim().toLowerCase())) && <div className="settings-theme-empty" role="status">{t("未找到匹配的配色")}</div>}
                  </div>
                    </div>
                    </section>
                    
                  </>}
                  {category === 'security' && <div key={securitySub} className={`settings-subview${subLeaving ? ' is-leaving' : ' is-entering'}`} data-dir={subDir} data-testid="settings-security-view">
                    {securitySub === 'password' ? <div className="settings-page" data-testid="settings-security-password">
                    <div className="settings-subhead">
                      <button type="button" className="settings-back" data-testid="security-back" onClick={() => { switchSecuritySub('main'); setPasswordResult(''); setPasswordConfirming(false) }}>‹ {t("返回安全")}</button>
                      <span>{t("登录口令")}</span>
                    </div>
                    <section className="settings-card">
                      <h4 className="settings-card-title">{passwordConfigured ? t("修改登录口令") : t("设置登录口令")}</h4>
                      <p className="settings-card-desc">{passwordConfigured ? t("修改后需要用新口令重新登录；忘记口令只能靠恢复码或重置数据。") : t("便捷模式下的口令是首次启动随机生成的，你并不知道。这里设置一个属于你的口令。")}</p>
                      <div className="settings-card-grid settings-card-grid-single">
                        {passwordConfigured && field('accountOldPassword', '当前口令', <input id="settings-accountOldPassword" type="password" autoComplete="current-password" className="settings-control" data-testid="account-old-password" disabled={passwordSaving} value={oldPassword} onChange={event => setOldPassword(event.target.value)} />)}
                        {field('accountNewPassword', '新口令', <input id="settings-accountNewPassword" type="password" autoComplete="new-password" className="settings-control" data-testid="account-new-password" disabled={passwordSaving} placeholder={t("至少 12 个字符")} value={newPassword} onChange={event => setNewPassword(event.target.value)} />)}
                        {field('accountConfirmPassword', '确认新口令', <input id="settings-accountConfirmPassword" type="password" autoComplete="new-password" className="settings-control" data-testid="account-confirm-password" disabled={passwordSaving} value={confirmPassword} onChange={event => setConfirmPassword(event.target.value)} />)}
                      </div>
                      <div className="settings-card-actions">
                        {passwordConfirming ? <div className="settings-confirm-card" role="group" aria-label={t(passwordConfigured ? '确认修改账号口令？' : '确认设置登录口令？')}>
                          <p>{t(passwordConfigured ? '确认修改账号口令？' : '确认设置登录口令？设置后请记牢，或启用恢复码。')}</p>
                          <div className="settings-card-actions">
                            <button type="button" className="settings-button settings-button-primary" data-testid="account-confirm-change" disabled={passwordSaving} onClick={() => void commitPassword()}>{t('确认')}</button>
                            <button type="button" className="settings-button" data-testid="account-cancel-change" disabled={passwordSaving} onClick={() => setPasswordConfirming(false)}>{t('取消')}</button>
                          </div>
                        </div> : <button type="button" className="settings-button settings-button-primary" data-testid="account-save-password" disabled={passwordSaving} onClick={savePassword}>{passwordSaving ? t('保存中…') : passwordConfigured ? t('修改口令') : t('设置口令')}</button>}
                      </div>
                      <p role="status" aria-live="polite" data-testid="account-password-result" className="settings-status">{passwordResult}</p>
                    </section>
                  </div> : <div className="settings-page" data-testid="account-security">
                    <section className="settings-card" aria-labelledby="settings-vault-heading">
                      <div className="settings-card-head-row">
                        <h4 id="settings-vault-heading" className="settings-card-title">{t("保险库保护模式")}</h4>
                        <label className="settings-vault-recovery settings-lock-inline"><input type="checkbox" disabled data-testid="lock-screen-mirror" checked={Boolean(settings.lockScreen)} onChange={() => undefined} />{t("开启锁屏（安全模块接入后可用）")}</label>
                      </div>
                      <div className="settings-vault-modes" role="radiogroup" aria-label={t("保险库保护模式")}>
                        {(['convenience', 'standard', 'strict'] as const).map(mode => <label key={mode} className="settings-vault-mode" data-selected={vaultMode === mode}>
                          <span className="settings-vault-mode-head"><input type="radio" name="vault-mode" data-testid={`vault-mode-${mode}`} checked={vaultMode === mode} disabled={!vaultStatus?.supportedModes.includes(mode)} onChange={() => { setVaultMode(mode); setRecoveryCode(''); setVaultResult('') }} /><strong>{t(mode === 'convenience' ? '便捷模式' : mode === 'standard' ? '标准模式' : '严格模式')}</strong></span>
                          <span className="settings-vault-mode-desc" title={t(mode === 'convenience' ? '本机免口令自动解锁，换机仍可用口令' : mode === 'standard' ? '只需口令即可解锁，可跨设备使用' : '需口令 + 本机，换机只能靠恢复码')}>{t(mode === 'convenience' ? '本机免口令' : mode === 'standard' ? '只需口令' : '口令 + 本机')}</span>
                        </label>)}
                      </div>
                      {!vaultStatus && <p className="settings-card-desc">{t('读取保险库状态失败，请稍后重试')}</p>}
                      {vaultStatus && !vaultStatus.dpapiAvailable && <p className="settings-card-desc">{t('当前平台不支持 DPAPI，仅可使用标准模式')}</p>}
                      <label className="settings-vault-recovery"><input type="checkbox" data-testid="vault-recovery-toggle" checked={vaultRecovery} onChange={event => { setVaultRecovery(event.target.checked); setRecoveryCode('') }} />{t(vaultStatus?.recoveryEnabled ? '保留恢复码（关闭后原码失效）' : '生成恢复码（默认关闭）')}</label>
                      <div className="settings-card-actions">
                        {vaultConfirming ? <div className="settings-confirm-card" role="group" aria-label={t('确认更改保险库保护？')}>
                          {vaultStatus?.recoveryUnlocked && vaultStatus.mode === 'strict' && vaultMode !== 'strict' && <p>{t('确认后原机器 DPAPI 绑定已解除')}</p>}
                          <p>{t(adopting ? '即将改为口令保护，并把这个新口令设为管理员登录口令。' : sameConvenience ? '确认保存保险库设置？' : vaultMode === 'strict' && !vaultRecovery ? '严格模式未启用恢复码，换机后不可恢复' : '确认更改保险库保护？')}</p>
                          {sameConvenience ? <p className="settings-card-desc">{t("同级保存不需要口令：便捷模式的主密钥由本机系统加密保管。")}</p> : adopting ? <>
                            <div className="settings-card-row"><span className="settings-label">{t('新口令')}</span><input type="password" autoComplete="new-password" className="settings-control" data-testid="vault-new-password" disabled={vaultSaving} placeholder={t("至少 12 个字符")} value={newVaultPassword} onChange={event => setNewVaultPassword(event.target.value)} /></div>
                            <div className="settings-card-row"><span className="settings-label">{t('确认新口令')}</span><input type="password" autoComplete="new-password" className="settings-control" data-testid="vault-new-confirm" disabled={vaultSaving} value={confirmVaultPassword} onChange={event => setConfirmVaultPassword(event.target.value)} /></div>
                            <p className="settings-card-desc">{t("便捷模式下没有设置过口令，切换后需要用它解锁；请记牢或启用恢复码。")}</p>
                          </> : <div className="settings-card-row"><span className="settings-label">{t('当前口令')}</span><input type="password" autoComplete="current-password" className="settings-control" data-testid="vault-current-password" disabled={vaultSaving} value={vaultPassword} onChange={event => setVaultPassword(event.target.value)} /></div>}
                          <div className="settings-card-actions">
                            <button type="button" className="settings-button settings-button-primary" data-testid="vault-confirm-mode" disabled={vaultSaving} onClick={() => void commitVault()}>{t('确认修改')}</button>
                            <button type="button" className="settings-button" data-testid="vault-cancel-mode" disabled={vaultSaving} onClick={() => { setVaultConfirming(false); setVaultPassword('') }}>{t('取消')}</button>
                          </div>
                        </div> : <button type="button" className="settings-button settings-button-primary" data-testid="vault-save-mode" disabled={!vaultStatus || vaultSaving} onClick={() => { setVaultConfirming(true); setVaultResult(''); setRecoveryCode('') }}>{t('保存保险库保护')}</button>}
                      </div>
                      {recoveryCode && <div className="settings-confirm-card" role="status">
                        <p>{t('恢复码只显示一次，请立即抄写并离线保存')}</p>
                        <code data-testid="vault-recovery-code">{recoveryCode}</code>
                        <div className="settings-card-actions"><button type="button" className="settings-button" data-testid="vault-recovery-copy" onClick={() => void copyRecovery()}>{t('复制恢复码')}</button></div>
                      </div>}
                      <p role="status" aria-live="polite" data-testid="vault-mode-result" className="settings-status">{vaultResult}</p>
                    </section>
                    <section className="settings-card settings-account-row">
                      <div className="settings-account-info">
                        <h4 className="settings-card-title">{t("登录口令")}</h4>
                        <p className="settings-card-desc" data-testid="account-password-state">{passwordConfigured ? t("已设置口令：可用于登录与解锁保险库。") : t("未设置口令：便捷模式自动生成的口令你不需要知道。")}</p>
                      </div>
                      <button type="button" className="settings-button" data-testid="account-password-enter" onClick={() => { switchSecuritySub('password'); setPasswordConfirming(false); setPasswordResult(''); setOldPassword(''); setNewPassword(''); setConfirmPassword('') }}>{passwordConfigured ? t('修改口令') : t('设置口令')}›</button>
                    </section>
                  </div>}
                  </div>}
                  {category === 'backup' && <BackupSettings />}
      {category === 'shortcuts' && <section className="settings-card settings-shortcuts-panel">
        <h4 className="settings-card-title">{t("快捷键（只读）")}</h4>
        <section data-testid="settings-shortcuts" aria-label={t("快捷键说明")}>{shortcutSpecs.map(spec => <p key={spec.keys} className="settings-card-hint">{`${spec.keys}：${t(spec.description)}`}</p>)}</section>
                  </section>}
                </div>}
              </div>
              <footer className="settings-footer">
                <button type="button" className="settings-button settings-restore" data-testid="settings-reset" disabled={loading || saving} onClick={() => { setSettings({ ...defaults }); setLanguage('zh-CN'); setTheme('dark'); setPaletteName('dark'); setColorSearch(''); setFollowBackground(true) }}>{t("恢复默认设置")}</button>
                <div className="settings-footer-actions">
                  <button type="button" className="settings-button settings-button-primary" data-testid="settings-save" disabled={loading || saving} onClick={() => void save()}>{saving ? t("保存中…") : loading ? t("读取中…") : t('保存')}</button>
                  <button type="button" className="settings-button" data-testid="settings-cancel" onClick={onClose}>{t('取消')}</button>
                </div>
              </footer>
            </div>
          </div>
        </div>
      </div>
    </div>}
  </div>, document.body)
}
