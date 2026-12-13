// 帮助信息对话框与统一的无障碍浮层容器。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：使用 portal 避免标题栏层叠；关闭时恢复背景滚动和触发器焦点。
import { useT } from '../lib/i18n'
import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { api } from '../lib/api'
import Logo from './Logo'
import { IconClose } from '../icons'
import '../styles/dialogs.css'

export type DialogProps = {
  open: boolean
  onClose: () => void
}

// 项目主页：既是「关于」里的入口，也是发布源所在仓库（检测更新的数据源就是它）。
const PROJECT_URL = 'https://github.com/bloodarea/TermDeck'

type DialogFrameProps = DialogProps & {
  id: string
  title: string
  children: ReactNode
  footer?: ReactNode
}

const focusableSelector = 'button:not(:disabled), a[href], input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])'

export function TitlebarDialog({ open, onClose, id, title, children, footer }: DialogFrameProps) {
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

  const dialogRef = useRef<HTMLElement>(null)
  const closeRef = useRef(onClose)
  closeRef.current = onClose

  useEffect(() => {
    if (!open) return
    const previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    const bodyOverflow = document.body.style.overflow
    const rootOverflow = document.documentElement.style.overflow
    document.body.style.overflow = 'hidden'
    document.documentElement.style.overflow = 'hidden'
    const dialog = dialogRef.current
    const focusable = () => Array.from(dialog?.querySelectorAll<HTMLElement>(focusableSelector) ?? [])
      .filter((element) => element.tabIndex >= 0 && element.getClientRects().length > 0)
    const focusFirst = () => (focusable()[0] ?? dialog)?.focus()
    focusFirst()

    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault()
        event.stopPropagation()
        closeRef.current()
      } else if (event.key === 'Tab' && dialog) {
        const elements = focusable()
        const first = elements[0]
        const last = elements[elements.length - 1]
        if (!first) {
          event.preventDefault()
          dialog.focus()
        } else if (event.shiftKey && (document.activeElement === first || !dialog.contains(document.activeElement))) {
          event.preventDefault()
          last.focus()
        } else if (!event.shiftKey && (document.activeElement === last || !dialog.contains(document.activeElement))) {
          event.preventDefault()
          first.focus()
        }
      }
    }
    const handleFocus = (event: FocusEvent) => {
      if (event.target instanceof Node && dialog && !dialog.contains(event.target)) focusFirst()
    }

    document.addEventListener('keydown', handleKeyDown, true)
    document.addEventListener('focusin', handleFocus)
    return () => {
      document.removeEventListener('keydown', handleKeyDown, true)
      document.removeEventListener('focusin', handleFocus)
      document.body.style.overflow = bodyOverflow
      document.documentElement.style.overflow = rootOverflow
      if (previousFocus?.isConnected) previousFocus.focus()
    }
  }, [open])

  if (!open && !isMounted) return null
  return createPortal(
    <div inert={!open} className={`td-dialog-mask${open ? '' : ' is-closing'}`} data-testid={`${id}-backdrop`} onClick={(event) => {
      if (event.target === event.currentTarget) onClose()
    }}>
      <section ref={dialogRef} className="td-dialog" role="dialog" aria-modal="true"
        aria-labelledby={`${id}-title`} data-testid={id} tabIndex={-1}>
        <div className="td-dialog-header">
          <h2 id={`${id}-title`}>{title}</h2>
          <button className="td-dialog-close" type="button" aria-label={t('关闭{title}', { title })}
            data-testid={`${id}-close`} onClick={onClose}>
            <IconClose size={16} />
          </button>
        </div>
        <div className="td-dialog-body" tabIndex={0} data-testid={`${id}-content`}>{children}</div>
        {footer && <div className="td-dialog-footer">{footer}</div>}
      </section>
    </div>,
    document.body,
  )
}

function LicenseDisclosure() {
  const t = useT()
  const [expanded, setExpanded] = useState(false)
  return <div className="td-dialog-license">
    <div className="td-dialog-pager" role="group" aria-label={t("关于页脚操作")}>
      <button type="button" className={`td-dialog-button${expanded ? ' is-active' : ''}`} aria-expanded={expanded}
        aria-controls="about-license-text" data-testid="about-license-toggle" onClick={() => setExpanded(!expanded)}>
        {t("开源许可")}
      </button>
      <a className="td-dialog-button" href={PROJECT_URL} target="_blank" rel="noopener noreferrer"
        data-testid="about-github">{t("访问 GitHub 主页")}</a>
    </div>
    {expanded && <p id="about-license-text" data-testid="about-license-text">
      {t("TermDeck 使用 React、xterm.js 等开源组件。各组件的版权归其原作者所有，使用与分发须遵循各自的开源许可；完整声明请查阅项目及依赖包随附的 LICENSE 文件。")}
    </p>}
  </div>
}

export default function AboutDialog(props: DialogProps) {
  const t = useT()
  // 版本号只有引擎一个来源（internal/api 的 Version），经 /api/version 读取：
  // 界面里绝不再写死版本号，否则发版必然漂移。
  const [version, setVersion] = useState<string | null>(null)
  const [versionFailed, setVersionFailed] = useState(false)
  useEffect(() => {
    if (!props.open) return
    let cancelled = false
    setVersionFailed(false)
    api.system.version()
      .then((res) => { if (!cancelled) setVersion(res.version) })
      .catch(() => { if (!cancelled) setVersionFailed(true) })
    return () => { cancelled = true }
  }, [props.open])
  return (
    <TitlebarDialog {...props} id="about-dialog" title={t("关于 TermDeck")} footer={<LicenseDisclosure />}>
      <div className="td-dialog-brand">
        <Logo size={64} className="td-dialog-logo" testId="about-dialog-logo" />
        <h3>TermDeck</h3>
        <p data-testid="about-version">
          {version ? t("版本 {version}", { version }) : versionFailed ? t("版本未知（读取不到引擎版本）") : t("读取版本…")}
        </p>
        <p>{t("简单、安全、稳定的本地部署终端工作台。")}</p>
        <small>React 19 / Go 1.27 / xterm.js</small>
      </div>
    </TitlebarDialog>
  )
}

const shortcuts = [
  ['通用', 'Ctrl + N', '新建 SSH 会话'],
  ['通用', 'Ctrl + ,', '打开设置'],
  ['通用', 'Ctrl + K', '打开快捷命令'],
  ['通用', 'Esc', '关闭当前浮层'],
  ['标签', 'Ctrl + Tab', '切换到下一个标签'],
  ['标签', 'Ctrl + Shift + Tab', '切换到上一个标签'],
  ['标签', 'Ctrl + W', '关闭当前标签'],
  ['终端', 'Ctrl + Shift + C', '复制选中内容'],
  ['终端', 'Ctrl + Shift + V', '粘贴'],
  ['终端', 'Ctrl + L', '清屏'],
  ['终端', 'Ctrl + + / Ctrl + -', '放大 / 缩小字号'],
  ['侧栏', 'Ctrl + B', '折叠 / 展开侧栏'],
] as const

export function ShortcutsDialog(props: DialogProps) {
  const t = useT()
  return <TitlebarDialog {...props} id="shortcuts-dialog" title={t("快捷键说明")}>
    <p>{t("常用操作速查。终端内的组合键可能由远端程序或浏览器优先处理。")}</p>
    <table className="td-dialog-shortcuts">
      <caption className="td-dialog-sr-only">{t("TermDeck 常用快捷键")}</caption>
      <thead><tr><th scope="col">{t("分类")}</th><th scope="col">{t("快捷键")}</th><th scope="col">{t("说明")}</th></tr></thead>
      <tbody>{shortcuts.map(([category, keys, description]) => <tr key={keys}>
        <th scope="row">{t(category)}</th><td><kbd>{keys}</kbd></td><td>{t(description)}</td>
      </tr>)}</tbody>
    </table>
  </TitlebarDialog>
}

const privacySections = [
  ['数据存储', '会话配置保存在本地部署服务的 SQLite 数据库中，不上传云端。你可以自行管理存储位置、访问权限和备份策略。请妥善保护本地设备及备份文件。'],
  ['凭证保护', '密码与私钥由后端保险库加密保管，绝不以明文下发到浏览器。连接时仅由后端在授权范围内使用凭据。保险库未解锁时拒绝访问，不会降级为明文存储。'],
  ['日志脱敏', '日志与错误信息自动脱敏，不记录密码、私钥或访问令牌等凭据。日志用于定位连接与运行问题，请限制日志文件的访问范围。提交截图或问题描述前，也请检查是否含有个人信息与敏感命令输出。'],
  ['数据收集', 'TermDeck 不收集任何使用统计与遥测数据，不接入广告追踪服务。会话内容和终端操作不会发送到统计平台。你主动建立的远程连接仍会与所选目标主机通信，请确认目标可信。'],
  ['数据删除', '你可以在设置中清空全部本地数据。清空操作不可撤销，操作前请确认必要的配置已完成备份。你自行保留的外部备份或导出文件，需要另外删除。'],
] as const

export function PrivacyDialog(props: DialogProps) {
  const t = useT()
  return <TitlebarDialog {...props} id="privacy-dialog" title={t("隐私协议")}
    footer={<button type="button" className="td-dialog-button td-dialog-button-primary"
      data-testid="privacy-accept" onClick={props.onClose}>{t("我已了解")}</button>}>
    <p>{t("TermDeck 尊重你的隐私。以下说明介绍本地部署环境中的数据处理与控制方式。")}</p>
    {privacySections.map(([heading, text]) => <section className="td-dialog-privacy-section" key={t(heading)}>
      <h3>{t(heading)}</h3><p>{t(text)}</p>
    </section>)}
  </TitlebarDialog>
}
