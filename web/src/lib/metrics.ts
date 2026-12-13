// 远端监控：按标签/会话配置隔离，只有可见 SSH 视图订阅时每 3 秒读取。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// null 不等于零；取消与代次检查共同阻止旧请求覆盖新会话。
import { useEffect, useMemo, useState, useSyncExternalStore } from 'react'
import { errorMessage, request } from './api'
import { useWorkspace } from '../sessions/store'

export interface Metrics {
  cpuPercent: number | null
  memUsedBytes: number | null
  memTotalBytes: number | null
  disks: { mount: string; usedBytes: number | null; totalBytes: number | null }[]
  netRxBps: number | null
  netTxBps: number | null
  uptimeSeconds: number | null
  load1: number | null
  collectedAt: string | null
  status: 'ok' | 'unavailable' | 'partial'
  errors?: string[]
}
export interface MetricsSnapshot { data: Metrics | null; loading: boolean; error: string }
const emptySnapshot: MetricsSnapshot = { data: null, loading: false, error: '' }
export const metricsAPI = {
  get: (sessionId: string, signal: AbortSignal) => request<Metrics>(`/api/sessions/${encodeURIComponent(sessionId)}/metrics`, { method: 'GET', signal }),
}

/** Injectable polling lifecycle; never overlaps requests or keeps data across target changes. */
export class MetricsPoller {
  private snapshot: MetricsSnapshot = emptySnapshot
  private listeners = new Set<() => void>()
  private controller: AbortController | null = null
  private timer: ReturnType<typeof setTimeout> | undefined
  private generation = 0
  constructor(
    private read = metricsAPI.get,
    private schedule = (callback: () => void, ms: number) => setTimeout(callback, ms),
    private cancel = (timer: ReturnType<typeof setTimeout>) => clearTimeout(timer),
  ) {}
  getSnapshot = () => this.snapshot
  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener) } }
  private publish(snapshot: MetricsSnapshot) { this.snapshot = snapshot; this.listeners.forEach((listener) => listener()) }
  setTarget(sessionId: string | null) {
    const generation = ++this.generation
    this.controller?.abort()
    if (this.timer !== undefined) this.cancel(this.timer)
    this.timer = undefined
    this.controller = null
    this.publish(sessionId ? { data: null, loading: true, error: '' } : emptySnapshot)
    if (!sessionId) return
    const poll = async () => {
      const controller = new AbortController()
      this.controller = controller
      try {
        const data = await this.read(sessionId, controller.signal)
        if (generation !== this.generation) return
        this.publish({ data, loading: false, error: '' })
      } catch (error) {
        if (generation !== this.generation || controller.signal.aborted) return
        // Failed refresh must not present old samples as current measurements.
        this.publish({ data: null, loading: false, error: errorMessage(error) })
      } finally {
        if (generation === this.generation) {
          this.controller = null
          this.timer = this.schedule(() => { void poll() }, 3000)
        }
      }
    }
    void poll()
  }
}

// Status bar and its information panel share one request stream per mounted pane.
const sources = new Map<string, { poller: MetricsPoller; users: number }>()
function sourceFor(key: string, sessionId: string) {
  return {
    subscribe: (listener: () => void) => {
      let source = sources.get(key)
      if (!source) { source = { poller: new MetricsPoller(), users: 0 }; sources.set(key, source) }
      source.users++
      const unsubscribe = source.poller.subscribe(listener)
      if (source.users === 1) source.poller.setTarget(sessionId)
      return () => {
        unsubscribe()
        if (--source.users === 0) { source.poller.setTarget(null); sources.delete(key) }
      }
    },
    getSnapshot: () => sources.get(key)?.poller.getSnapshot() ?? emptySnapshot,
  }
}
const inactiveSource = { subscribe: () => () => {}, getSnapshot: () => emptySnapshot }
export function useMetrics(tabId: string | null | undefined, enabled = true): MetricsSnapshot {
  const sessionId = useWorkspace((state) => state.tabs.find((tab) => tab.id === tabId)?.sessionId)
  const updatedAt = useWorkspace((state) => state.sessions.find((session) => session.id === sessionId)?.updatedAt ?? '')
  const terminalVisible = useWorkspace((state) => state.view === 'terminal' && (state.viewModes[tabId ?? ''] ?? 'ssh') === 'ssh')
  const [pageVisible, setPageVisible] = useState(() => typeof document === 'undefined' || document.visibilityState !== 'hidden')
  useEffect(() => {
    const update = () => setPageVisible(document.visibilityState !== 'hidden')
    document.addEventListener('visibilitychange', update)
    return () => document.removeEventListener('visibilitychange', update)
  }, [])
  const key = enabled && terminalVisible && pageVisible && tabId && sessionId ? JSON.stringify([tabId, sessionId, updatedAt]) : ''
  const source = useMemo(() => key && sessionId ? sourceFor(key, sessionId) : inactiveSource, [key, sessionId])
  return useSyncExternalStore(source.subscribe, source.getSnapshot, source.getSnapshot)
}

export const formatPercent = (value: number | null | undefined) => value == null || !Number.isFinite(value) ? '—' : `${Number(value.toFixed(1))}%`
export function formatBytes(value: number | null | undefined): string {
  if (value == null || !Number.isFinite(value)) return '—'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let index = 0
  while (Math.abs(value) >= 1024 && index < units.length - 1) { value /= 1024; index++ }
  return `${Number(value.toFixed(1))} ${units[index]}`
}
export const formatMemory = (used: number | null | undefined, total: number | null | undefined) => used == null && total == null ? '—' : `${formatBytes(used)} / ${formatBytes(total)}`
export function formatUptime(seconds: number | null | undefined): string {
  if (seconds == null || !Number.isFinite(seconds)) return '—'
  const minutes = Math.floor(seconds / 60)
  return `${Math.floor(minutes / 1440)} 天 ${Math.floor(minutes / 60) % 24} 小时 ${minutes % 60} 分钟`
}
export function metricsUnavailable(snapshot: MetricsSnapshot): string {
  if (snapshot.error) return `监控不可用：${snapshot.error}`
  if (!snapshot.data) return snapshot.loading ? '正在采集远端监控…' : '暂无远端监控数据'
  if (snapshot.data.status === 'ok') return ''
  const reason = snapshot.data.errors?.filter(Boolean).join('；') || '目标未提供完整的监控数据'
  return `${snapshot.data.status === 'partial' ? '部分监控不可用' : '监控不可用'}：${reason}`
}
