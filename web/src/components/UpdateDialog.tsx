// UpdateDialog.tsx：帮助菜单「检测更新」的完整更新入口——检查 → 下载并校验（prepare）→ 重启并更新（apply 后轮询版本，变化后进入 done）。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 查询失败必须显示错误 + 「重试」，绝不能退化成「已是最新版本」。
//  2. 下载、校验、替换全部由引擎完成：前端只调 prepare/apply，绝不自行下载或解包更新包。
//  3. 骨架屏与结论共用同一容器宽度，避免结果出现时浮层跳动。
//  4. 关掉浮层后重新打开必须重新查询，结论不能缓存成旧版本。
//  5. 引擎重启会作废登录态：轮询到版本号变化只进入 done 终态、停止轮询，绝不自动 reload
//     （否则旧标签会落到 403 提示页）；是否重新加载交给用户点「重新加载」。超时如实报错不假装成功。
//  6. applying 与 done 期间忽略背景点击 / Escape / 关闭按钮，避免用户错过完成提示。
//  7. status 只是补充证据：读取失败（旧引擎没有 /api/update/status）必须静默降级为「只走 check」的既有流程，
//     绝不能把对话框置成错误态；status 说 ready 时直接复用已落盘的包，绝不再调一次 prepare。
//  8. status 里的 lastError（启动器回滚记录）在任何阶段都要显示，且只能来自 status——不缓存到本地。
import { useEffect, useRef, useState } from 'react'
import { api, errorMessage } from '../lib/api'
import type { UpdateCheck, UpdateStatus } from '../lib/api'
import { useT } from '../lib/i18n'
import { TitlebarDialog } from './AboutDialog'
import type { DialogProps } from './AboutDialog'

/** 重启后每 1 秒读一次引擎版本，最多等 60 秒。 */
const RESTART_POLL_INTERVAL_MS = 1000
const RESTART_TIMEOUT_MS = 60_000
/** lastError.error 可能是整段启动器输出：补充文本只截前 200 个字符。 */
const LAST_ERROR_DETAIL_LIMIT = 200

type Phase =
  | { kind: 'checking' }
  | { kind: 'checkError'; message: string }
  | { kind: 'ready'; result: UpdateCheck }
  | { kind: 'preparing' }
  | { kind: 'prepareError'; message: string }
  // resumed：本次是复用 status 里「已下载并校验」的结果，而不是刚跑完 prepare。
  | { kind: 'prepared'; version: string; currentVersion: string; resumed: boolean }
  | { kind: 'applying'; baselineVersion: string }
  | { kind: 'done'; version: string }
  | { kind: 'applyError'; message: string }
  | { kind: 'restartTimeout' }

function formatPublished(raw?: string): string {
  if (!raw) return ''
  const at = new Date(raw)
  return Number.isNaN(at.getTime()) ? '' : at.toLocaleDateString()
}

/** 按字符截断，结果长度不超过 limit（超长时用省略号占最后一位，便于看出被截过）。 */
function truncate(text: string, limit: number): string {
  if (text.length <= limit) return text
  return `${text.slice(0, Math.max(0, limit - 1))}…`
}

/** 从 status.lastError 取可展示文本。字段全部可能缺失，缺失时不能伪造原因。 */
function lastErrorTexts(status: UpdateStatus | null): { reason: string; detail: string } {
  const last = status?.lastError
  const reason = typeof last?.reason === 'string' ? last.reason.trim() : ''
  const error = typeof last?.error === 'string' ? last.error.trim() : ''
  // reason 缺失时退回 error，避免出现「…原版本：」这样的空结论。
  const primary = reason || error
  return { reason: primary, detail: error && error !== primary ? error : '' }
}

/** 标题随阶段变化；返回的是文案键，交给 t() 翻译。 */
function titleKey(phase: Phase): string {
  switch (phase.kind) {
    case 'checking': return '检测更新'
    case 'checkError': return '检测更新失败'
    case 'preparing': return '正在准备更新'
    case 'prepareError': return '更新准备失败'
    case 'prepared': return '更新已就绪'
    case 'applying': return '正在重启'
    case 'done': return '更新完成'
    case 'applyError':
    case 'restartTimeout': return '更新未完成'
    case 'ready': return phase.result.updateAvailable ? '检测到新版本' : '已是最新版本'
  }
}

export default function UpdateDialog({ open, onClose }: DialogProps) {
  const t = useT()
  const [phase, setPhase] = useState<Phase>({ kind: 'checking' })
  // status 只影响「能否复用已下载的包」与提示文案，不参与九态判定；null = 没读到（旧引擎）。
  const [status, setStatus] = useState<UpdateStatus | null>(null)
  const [attempt, setAttempt] = useState(0)
  // 每次异步流程领一个序号：关闭/重开后旧请求返回时不再改动界面。
  const runRef = useRef(0)
  const baselineRef = useRef('')
  // 已就绪的版本号：来自 prepare 返回值或 status.state === 'ready'。非空表示 apply 前不必再 prepare。
  const preparedRef = useRef<string | null>(null)
  // status 已把界面推进到 prepared：后续 check 结果只用来补齐当前版本号，不回退成「检测到新版本」。
  const resumedRef = useRef(false)

  const startRun = () => { runRef.current += 1; return runRef.current }
  const isCurrent = (run: number) => runRef.current === run

  useEffect(() => {
    if (!open) return
    let cancelled = false
    const run = startRun()
    preparedRef.current = null
    resumedRef.current = false
    baselineRef.current = ''
    setStatus(null)
    setPhase({ kind: 'checking' })
    // status 与 check 并行发出，互不阻塞：status 失败（旧引擎 404）只静默降级，不改变阶段。
    api.update.status()
      .then((info) => {
        if (cancelled || !isCurrent(run)) return
        setStatus(info)
        if (info.state !== 'ready' || !info.version) return
        // 上次已经下载并校验完，只是没点重启：直接进 prepared，绝不再 prepare 一次。
        preparedRef.current = info.version
        resumedRef.current = true
        setPhase({ kind: 'prepared', version: info.version, currentVersion: baselineRef.current, resumed: true })
      })
      .catch(() => { /* 旧引擎没有 /api/update/status：静默降级为只走 check 的既有流程。 */ })
    api.update.check()
      .then((result) => {
        if (cancelled || !isCurrent(run)) return
        baselineRef.current = result.currentVersion ?? ''
        if (resumedRef.current) {
          // 已由 status 恢复成 prepared：只补齐当前版本号，别把可用状态覆盖回 ready。
          setPhase((prev) => (prev.kind === 'prepared' && !prev.currentVersion
            ? { ...prev, currentVersion: baselineRef.current }
            : prev))
          return
        }
        setPhase({ kind: 'ready', result })
      })
      .catch((error: unknown) => {
        if (cancelled || !isCurrent(run)) return
        // status 已给出可执行结论（包已就绪）时不因 check 失败把它变成错误态。
        if (resumedRef.current) return
        setPhase({ kind: 'checkError', message: errorMessage(error) })
      })
    return () => { cancelled = true }
    // startRun/isCurrent 只操作 ref，重新渲染不改变语义。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, attempt])

  // applying 阶段：每秒读一次引擎版本，直到版本号变化（进入 done 终态）或超时。
  // done 不是 applying，effect 随之清理：不会再有新的 timer，也没有残留的 reload。
  useEffect(() => {
    if (phase.kind !== 'applying') return
    const baseline = phase.baselineVersion
    let cancelled = false
    let timer = 0
    const deadline = Date.now() + RESTART_TIMEOUT_MS
    function schedule() {
      timer = window.setTimeout(() => { void poll() }, RESTART_POLL_INTERVAL_MS)
    }
    async function poll() {
      if (cancelled) return
      let next: string | null = null
      try { next = (await api.system.version()).version } catch { next = null }
      if (cancelled) return
      // 引擎替换期间连接被拒是预期现象：读不到就继续等，不据此判定失败。
      if (next && baseline && next !== baseline) {
        // 版本已变化：引擎已重启，登录态随之作废。这里停在完成态，由用户决定是否重新加载。
        setPhase({ kind: 'done', version: next })
        return
      }
      if (Date.now() >= deadline) { setPhase({ kind: 'restartTimeout' }); return }
      schedule()
    }
    schedule()
    return () => { cancelled = true; window.clearTimeout(timer) }
  }, [phase])

  // done 终态不允许关闭：用户需要先看到「已更新到 X」与重新进入的说明。
  const closeable = phase.kind !== 'applying' && phase.kind !== 'done'

  const runPrepare = () => {
    const run = startRun()
    setPhase({ kind: 'preparing' })
    api.update.prepare()
      .then((info) => {
        if (!isCurrent(run)) return
        preparedRef.current = info.version
        setPhase({ kind: 'prepared', version: info.version, currentVersion: baselineRef.current, resumed: false })
      })
      .catch((error: unknown) => {
        if (!isCurrent(run)) return
        setPhase({ kind: 'prepareError', message: errorMessage(error) })
      })
  }

  const runApply = () => {
    if (!preparedRef.current) { runPrepare(); return }
    const run = startRun()
    const baselineVersion = baselineRef.current
    setPhase({ kind: 'applying', baselineVersion })
    api.update.apply()
      .catch((error: unknown) => {
        if (!isCurrent(run)) return
        setPhase({ kind: 'applyError', message: errorMessage(error) })
      })
  }

  // 重启期间与完成态浮层不可关闭：留下界面告诉用户发生了什么、下一步怎么做。
  const requestClose = () => { if (!closeable) return; onClose() }

  const footer = (() => {
    switch (phase.kind) {
      case 'checking':
      case 'preparing':
      case 'applying':
        return undefined
      case 'done':
        return <>
          <button type="button" className="td-dialog-button" data-testid="update-dialog-dismiss" onClick={onClose}>{t('关闭')}</button>
          <button type="button" className="td-dialog-button td-dialog-button-primary" data-testid="update-dialog-reload"
            onClick={() => { window.location.reload() }}>{t('重新加载')}</button>
        </>
      case 'checkError':
      case 'prepareError':
        return <>
          <button type="button" className="td-dialog-button" data-testid="update-dialog-dismiss" onClick={onClose}>{t('关闭')}</button>
          <button type="button" className="td-dialog-button td-dialog-button-primary" data-testid="update-dialog-retry"
            onClick={() => { if (phase.kind === 'checkError') setAttempt((n) => n + 1); else runPrepare() }}>{t('重试')}</button>
        </>
      case 'applyError':
        return <>
          <button type="button" className="td-dialog-button" data-testid="update-dialog-dismiss" onClick={onClose}>{t('关闭')}</button>
          <button type="button" className="td-dialog-button td-dialog-button-primary" data-testid="update-dialog-retry" onClick={runApply}>{t('重试')}</button>
        </>
      case 'prepared':
        return <>
          <button type="button" className="td-dialog-button" data-testid="update-dialog-later" onClick={onClose}>{t('稍后')}</button>
          <button type="button" className="td-dialog-button td-dialog-button-primary" data-testid="update-dialog-apply" onClick={runApply}>
            {t('重启并更新')}
          </button>
        </>
      case 'restartTimeout':
        return <button type="button" className="td-dialog-button td-dialog-button-primary" data-testid="update-dialog-dismiss" onClick={onClose}>{t('关闭')}</button>
      case 'ready':
        return phase.result.updateAvailable ? <>
          <button type="button" className="td-dialog-button" data-testid="update-dialog-later" onClick={onClose}>{t('稍后')}</button>
          <button type="button" className="td-dialog-button td-dialog-button-primary" data-testid="update-dialog-update" onClick={runPrepare}>{t('更新')}</button>
        </> : <button type="button" className="td-dialog-button td-dialog-button-primary" data-testid="update-dialog-confirm" onClick={onClose}>{t('确定')}</button>
    }
  })()

  const result = phase.kind === 'ready' ? phase.result : null
  // status.lastError：启动器回滚时写下的失败记录，任何阶段都要看到，且下次打开仍然存在。
  const failure = lastErrorTexts(status)
  // status.state === 'applying' 说明上次重启流程被打断（引擎还活着才有 status 可读）。
  // 自己正在 apply 或已经 done 时不再重复提示，避免和新流程的文案打架。
  const interrupted = status?.state === 'applying' && phase.kind !== 'applying' && phase.kind !== 'done'

  return (
    <TitlebarDialog open={open} onClose={requestClose} id="update-dialog" title={t(titleKey(phase))} footer={footer}>
      {failure.reason.length > 0 && (
        <div className="td-dialog-update-alert" data-testid="update-dialog-last-error" role="alert">
          <p>{t('上次更新失败，已回滚到原版本：{reason}', { reason: failure.reason })}</p>
          {failure.detail && <p><small>{t('错误详情：{error}', { error: truncate(failure.detail, LAST_ERROR_DETAIL_LIMIT) })}</small></p>}
        </div>
      )}

      {interrupted && (
        <p className="td-dialog-update-notice" data-testid="update-dialog-applying-interrupted" role="status" aria-live="polite">
          {t('上次更新正在重启时中断，如仍在使用旧版本请重试')}
        </p>
      )}

      {(phase.kind === 'checking' || phase.kind === 'preparing') && (
        <div className="td-dialog-skeleton" data-testid="update-dialog-skeleton" aria-hidden="true">
          <span className="td-dialog-skeleton-bar" />
          <span className="td-dialog-skeleton-bar is-medium" />
          <span className="td-dialog-skeleton-bar is-short" />
        </div>
      )}

      {phase.kind === 'checking' && (
        <p className="td-dialog-update-status" data-testid="update-dialog-check-status" role="status" aria-live="polite">
          {t('正在检测更新…')}
        </p>
      )}

      {phase.kind === 'preparing' && (
        <p className="td-dialog-update-status" data-testid="update-dialog-prepare-status" role="status" aria-live="polite">
          {t('正在下载并校验更新…')}
        </p>
      )}

      {phase.kind === 'prepared' && <>
        <p className="td-dialog-update-status" data-testid="update-dialog-prepared" role="status" aria-live="polite">
          {t('已下载并校验 {version}，重启后生效', { version: phase.version })}
        </p>
        {phase.currentVersion && (
          <p><small data-testid="update-dialog-current">{t('当前版本：{version}', { version: phase.currentVersion })}</small></p>
        )}
        {phase.resumed && (
          <p><small data-testid="update-dialog-resume">{t('上次已下载并校验完成，本次无需重新下载。')}</small></p>
        )}
      </>}

      {phase.kind === 'applying' && <>
        <p className="td-dialog-update-status" data-testid="update-dialog-restarting" role="status" aria-live="polite">
          {t('正在重启…')}
        </p>
        <p><small>{t('TermDeck 正在重启，完成后这里会给出重新进入的提示。')}</small></p>
      </>}

      {phase.kind === 'done' && (
        <div data-testid="update-dialog-done">
          <p className="td-dialog-update-status" role="status" aria-live="polite">
            {t('已更新到 {version}', { version: phase.version })}
          </p>
          <p><small>{t('出于安全考虑，登录态已随引擎重启失效。请用启动窗口（或自动打开的新标签页）里的访问地址重新进入。')}</small></p>
        </div>
      )}

      {(phase.kind === 'checkError' || phase.kind === 'prepareError' || phase.kind === 'applyError') && (
        <p className="td-dialog-error" data-testid="update-dialog-error">{phase.message}</p>
      )}

      {phase.kind === 'restartTimeout' && (
        <p className="td-dialog-error" data-testid="update-dialog-timeout" role="alert" aria-live="assertive">
          {t('重启超时，请手动重启 TermDeck')}
        </p>
      )}

      {result && <>
        <p data-testid="update-dialog-current">{t('当前版本：{version}', { version: result.currentVersion })}</p>
        {result.updateAvailable && <>
          <p data-testid="update-dialog-latest">{t('最新版本：{version}', { version: result.latestVersion })}</p>
          {formatPublished(result.publishedAt) && <p><small>{t('发布日期：{date}', { date: formatPublished(result.publishedAt) })}</small></p>}
          {result.prerelease && <p><small>{t('该版本标记为预发布，可能仍有问题。')}</small></p>}
        </>}
        {!result.updateAvailable && <p><small>{t('已核对项目发布页与当前运行版本。')}</small></p>}
      </>}
    </TitlebarDialog>
  )
}
