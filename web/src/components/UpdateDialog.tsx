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
import { useEffect, useRef, useState } from 'react'
import { api, errorMessage } from '../lib/api'
import type { UpdateCheck, UpdatePrepareResult } from '../lib/api'
import { useT } from '../lib/i18n'
import { TitlebarDialog } from './AboutDialog'
import type { DialogProps } from './AboutDialog'

/** 重启后每 1 秒读一次引擎版本，最多等 60 秒。 */
const RESTART_POLL_INTERVAL_MS = 1000
const RESTART_TIMEOUT_MS = 60_000

type Phase =
  | { kind: 'checking' }
  | { kind: 'checkError'; message: string }
  | { kind: 'ready'; result: UpdateCheck }
  | { kind: 'preparing' }
  | { kind: 'prepareError'; message: string }
  | { kind: 'prepared'; info: UpdatePrepareResult; currentVersion: string }
  | { kind: 'applying'; baselineVersion: string }
  | { kind: 'done'; version: string }
  | { kind: 'applyError'; message: string }
  | { kind: 'restartTimeout' }

function formatPublished(raw?: string): string {
  if (!raw) return ''
  const at = new Date(raw)
  return Number.isNaN(at.getTime()) ? '' : at.toLocaleDateString()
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
  const [attempt, setAttempt] = useState(0)
  // 每次异步流程领一个序号：关闭/重开后旧请求返回时不再改动界面。
  const runRef = useRef(0)
  const baselineRef = useRef('')
  const preparedRef = useRef<UpdatePrepareResult | null>(null)

  const startRun = () => { runRef.current += 1; return runRef.current }
  const isCurrent = (run: number) => runRef.current === run

  useEffect(() => {
    if (!open) return
    let cancelled = false
    const run = startRun()
    preparedRef.current = null
    setPhase({ kind: 'checking' })
    api.update.check()
      .then((result) => {
        if (cancelled || !isCurrent(run)) return
        baselineRef.current = result.currentVersion ?? ''
        setPhase({ kind: 'ready', result })
      })
      .catch((error: unknown) => {
        if (cancelled || !isCurrent(run)) return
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
        preparedRef.current = info
        setPhase({ kind: 'prepared', info, currentVersion: baselineRef.current })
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

  return (
    <TitlebarDialog open={open} onClose={requestClose} id="update-dialog" title={t(titleKey(phase))} footer={footer}>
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
          {t('已下载并校验 {version}，重启后生效', { version: phase.info.version })}
        </p>
        <p><small data-testid="update-dialog-current">{t('当前版本：{version}', { version: phase.currentVersion })}</small></p>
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
