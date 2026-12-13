// 后端 REST 客户端：同源 Cookie 鉴权、契约 DTO 与统一错误。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：凭证只写不读，不持久化；响应中的明文凭证一律拒绝。
export type SessionProtocol = 'ssh' | 'telnet' | 'serial' | 'local'
export interface SessionOptions extends Record<string, unknown> { serialPort?: string; baud?: number }
export interface SessionSummary {
  /** Older servers omit protocol; those sessions are SSH. */
  protocol?: SessionProtocol
  id: string
  name: string
  host: string
  port: number
  user: string
  authType: 'password' | 'privatekey' | 'interactive'
  group: string
  color: string
  remark: string
  encoding: string
  agentAllowed: boolean
  sortOrder: number
  hasPassword: boolean
  hasPrivateKey: boolean
  hasPassphrase: boolean
  hasProxyPassword?: boolean
  hasJumpPassword?: boolean
  options: SessionOptions
  createdAt: string
  updatedAt: string
  lastConnectedAt: string | null
}

export interface SessionCredential { password?: string; privateKey?: string; passphrase?: string; proxyPassword?: string; jumpPassword?: string; jumpPrivateKey?: string }
type SessionCommon = Pick<SessionSummary, 'name' | 'group' | 'color' | 'remark' | 'encoding' | 'agentAllowed' | 'options'>
export type SessionInput = SessionCommon & (
  | { protocol?: 'ssh'; host: string; port: number; user: string; authType: SessionSummary['authType']; credential?: SessionCredential }
  | { protocol: 'telnet'; host: string; port: number; user?: never; authType?: never; credential?: never }
  | { protocol: 'serial'; options: SessionOptions & { serialPort: string; baud: number }; host?: never; port?: never; user?: never; authType?: never; credential?: never }
  | { protocol: 'local'; host?: never; port?: never; user?: never; authType?: never; credential?: never }
)
export type SessionWrite = SessionInput
export type SessionPatch = Partial<Pick<SessionSummary, 'name' | 'color' | 'group' | 'remark' | 'agentAllowed' | 'encoding'>>
export type SessionTestPayload = ({ sessionId: string } | Pick<SessionSummary, 'host' | 'port' | 'user' | 'authType'>) & { sessionId?: string; credential?: SessionCredential; options?: SessionOptions }
  | { protocol: 'telnet'; host: string; port: number }
  | { protocol: 'serial'; options: SessionOptions & { serialPort: string; baud: number } }
  | { protocol: 'local' }
export type SessionTestResult = { ok: true; fingerprint?: string; keyType?: string; message?: string } | { ok: false; error: { code: string; message: string }; fingerprint?: string; keyType?: string }
export interface HostKeyPayload { host: string; port: number; keyType: string; fingerprint: string }
export interface HostKeyResult extends HostKeyPayload { known: boolean }
export interface SessionExport { version: 1; exportedAt: string; sessions: SessionSummary[] }
export interface SessionImport { version: 1; sessions: unknown[] }
export interface ImportResult { created?: number; imported?: number; updated?: number; skipped: number | { index: number; reason: string }[]; errors?: { index: number; message: string }[] }
export interface BatchResult { sessionId: string; ok: boolean; error?: string }
export interface Backup { version: 1; exportedAt?: string; sessions: unknown[]; quickCommands: unknown[]; preferences: Record<string, unknown> }
export function importResultMessage(result: ImportResult): string {
  const skipped = Array.isArray(result.skipped) ? result.skipped : []
  const reasons = [...skipped.map(item => `第 ${item.index + 1} 项：${item.reason}`), ...(result.errors ?? []).map(item => `第 ${item.index + 1} 项：${item.message}`)]
  return `导入完成：新增 ${result.created ?? result.imported ?? 0}，更新 ${result.updated ?? 0}，跳过 ${Array.isArray(result.skipped) ? result.skipped.length : result.skipped ?? 0}${reasons.length ? `；${reasons.join('；')}` : ''}`
}
export interface AuthUser { id: string; username: string; role: 'admin' | 'agent'; agentScoped: boolean }
export type VaultMode = 'convenience' | 'standard' | 'strict'
export interface VaultStatus { mode: VaultMode; supportedModes: VaultMode[]; dpapiAvailable: boolean; recoveryEnabled: boolean; generation: number; locked: boolean; reason?: string; recoveryUnlocked?: boolean }
export interface VaultSaveResult extends VaultStatus { recoveryCode?: string; warning?: string; downgradedFrom?: VaultMode }
export interface AuditEntry { at: string; actor: string; action: string; target: string; result: string }
export interface HealthStatus { status: string; version: string; uptimeSeconds: number; loopbackOnly: boolean }
export interface UpdateCheck {
  currentVersion: string
  latestVersion: string
  updateAvailable: boolean
  prerelease?: boolean
  releaseName?: string
  releaseUrl?: string
  publishedAt?: string
  checkedAt?: string
}

/** 引擎侧 prepare 成功后的落盘摘要；字段由后端契约冻结，前端只读不改。 */
export interface UpdatePrepareResult {
  version: string
  packageSha256: string
  packageBytes: number
  dataVersion: number
  minLauncherVersion: string
  launcherVerified: boolean
  preparedAt: string
  staging: string
  downloadBytes: number
}
export interface UpdateApplyResult { accepted: boolean; version: string; restarting: boolean }
export interface UpdateStatus {
  state: 'idle' | 'ready' | 'applying'
  version: string
  preparedAt: string
  // 启动器回滚时写下的失败记录。旧引擎没有这个字段（也不会报错），因此整段可选；
  // 字段本身也可能缺失，读取方必须先判断存在性再展示。
  lastError?: { stage?: string; reason?: string; error?: string; time?: string } | null
}

export class ApiError extends Error {
  constructor(public code: string, message: string, public status: number) {
    super(message)
    this.name = 'ApiError'
  }
}
export const errorMessage = (error: unknown) => error instanceof Error ? error.message : '请求失败，请重试'
const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value)

export function safeOptions(value: Record<string, unknown>): Record<string, unknown> {
  const clean = (item: unknown): unknown => Array.isArray(item) ? item.map(clean) : isRecord(item)
    ? Object.fromEntries(Object.entries(item).filter(([key]) => !/(password|passphrase|privatekey|token|secret|credential)/i.test(key)).map(([key, child]) => [key, clean(child)]))
    : item
  return clean(value) as Record<string, unknown>
}

function rejectPlaintext(value: unknown): void {
  if (Array.isArray(value)) { value.forEach(rejectPlaintext); return }
  if (!isRecord(value)) return
  for (const [key, item] of Object.entries(value)) {
    if (/^(password|privateKey|passphrase|proxyPassword|jumpPassword|jumpPrivateKey|token|secret|credential)$/i.test(key) && item != null && item !== '') {
      throw new ApiError('unsafe_response', '服务端响应包含不安全的凭证字段，已拒绝读取', 502)
    }
    rejectPlaintext(item)
  }
}

export type PortForwardType = 'local' | 'remote' | 'dynamic'
export interface PortForward {
  id: string; sessionId: string; type: PortForwardType; listenHost: string; listenPort: number
  targetHost: string; targetPort: number; state: string
  remoteHost?: string; remotePort?: number; localHost?: string; localPort?: number
}
export type PortForwardInput =
  | { sessionId: string; type: 'local'; listenHost: string; listenPort: number; targetHost: string; targetPort: number }
  | { sessionId: string; type: 'remote'; remoteHost: string; remotePort: number; localHost: string; localPort: number }
  | { sessionId: string; type: 'dynamic'; listenHost: string; listenPort: number; socksUsername?: string; socksPassword?: string }
export interface SessionLog { name: string; size: number; modTime: string }

export async function request<T>(path: string, init?: Omit<RequestInit, 'method'> & { method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE' }, responseType: 'json' | 'blob' = 'json'): Promise<T> {
  let res: Response
  try {
    res = await fetch(path, {
      ...init,
      credentials: 'include',
      headers: (() => { const headers = new Headers(init?.headers); if (!(init?.body instanceof FormData) && !headers.has('Content-Type')) headers.set('Content-Type', 'application/json'); return headers })(),
    })
  } catch (error) {
    if (error instanceof DOMException && error.name === 'AbortError') throw new ApiError('aborted', '请求已取消', 0)
    throw new ApiError('network', '无法连接服务器，请检查网络后重试', 0)
  }
  if (!res.ok) {
    let body: unknown
    try { body = await res.json() } catch { body = null }
    const detail = isRecord(body) && isRecord(body.error) ? body.error : null
    const code = typeof detail?.code === 'string' ? detail.code : `http_${res.status}`
    const message = typeof detail?.message === 'string' ? detail.message : `请求失败：HTTP ${res.status}`
    if (res.status === 401 && !path.startsWith('/api/auth/')) window.dispatchEvent(new Event('termdeck:unauthorized'))
    throw new ApiError(code, message, res.status)
  }
  if (res.status === 204) return undefined as T
  if (responseType === 'blob') return await res.blob() as T
  let body: unknown
  try { body = await res.json() } catch { throw new ApiError('invalid_response', '服务器返回了无效响应，请重试', res.status) }
  rejectPlaintext(body)
  return body as T
}

const json = (body: unknown) => JSON.stringify(body)
const encoded = (value: string) => encodeURIComponent(value)
export const api = {
  vault: {
    get: () => request<VaultStatus>('/api/security/vault'),
    save: (mode: VaultMode, currentPassword: string, recovery: 'keep' | 'off' | 'generate', adopt?: { newPassword: string; confirmPassword: string }) => request<VaultSaveResult>('/api/security/vault', { method: 'PUT', body: JSON.stringify({ mode, currentPassword, recovery, ...adopt }) }),
    unlockRecovery: (recoveryCode: string) => request<{ unlocked: boolean }>('/api/auth/unlock-recovery', { method: 'POST', body: json({ recoveryCode }) }),
  },
  auth: {
    login: (username: string, password: string) => request<{ user: AuthUser }>('/api/auth/login', { method: 'POST', body: json({ username, password }) }),
    changePassword: (oldPassword: string, newPassword: string) => request<{ recoveryInvalidated?: boolean } | void>('/api/auth/password', { method: 'POST', body: json({ oldPassword, newPassword }) }),
    setPassword: (newPassword: string) => request<{ passwordConfigured: boolean }>('/api/auth/password', { method: 'POST', body: json({ newPassword }) }),
    accountStatus: () => request<{ user: AuthUser; defaultPassword: boolean; passwordNotice?: boolean; passwordConfigured?: boolean; tokenGate?: boolean }>('/api/auth/me'),
    ackPasswordNotice: () => request<void>('/api/auth/password-notice', { method: 'POST' }),
    logout: () => request<void>('/api/auth/logout', { method: 'POST' }),
    me: () => request<{ user: AuthUser; passwordConfigured?: boolean; tokenGate?: boolean }>('/api/auth/me'),
  },
  update: {
    check: () => request<UpdateCheck>('/api/update/check'),
    // 下载与校验全部由引擎完成：前端只发请求、只读摘要，绝不自行下载或解包更新包。
    prepare: () => request<UpdatePrepareResult>('/api/update/prepare', { method: 'POST' }),
    apply: () => request<UpdateApplyResult>('/api/update/apply', { method: 'POST' }),
    status: () => request<UpdateStatus>('/api/update/status'),
  },
  system: {
    version: () => request<{ version: string }>('/api/version'),
  },
  sessions: {
    list: (query: { q?: string; group?: string } = {}) => {
      const params = new URLSearchParams()
      if (query.q) params.set('q', query.q)
      if (query.group) params.set('group', query.group)
      return request<{ sessions: SessionSummary[] }>(`/api/sessions${params.size ? `?${params}` : ''}`)
    },
    create: (payload: SessionWrite) => request<{ session: SessionSummary }>('/api/sessions', { method: 'POST', body: json(payload) }),
    update: (id: string, payload: SessionWrite) => request<{ session: SessionSummary }>(`/api/sessions/${encoded(id)}`, { method: 'PUT', body: json(payload) }),
    patch: (id: string, payload: Partial<Pick<SessionSummary, 'name' | 'color' | 'group' | 'remark' | 'agentAllowed' | 'encoding'>>) => request<{ session: SessionSummary }>(`/api/sessions/${encoded(id)}`, { method: 'PATCH', body: json(payload) }),
    remove: (id: string) => request<void>(`/api/sessions/${encoded(id)}`, { method: 'DELETE' }),
    clone: (id: string) => request<{ session: SessionSummary }>(`/api/sessions/${encoded(id)}/clone`, { method: 'POST', body: '{}' }),
    reorder: (group: string, ids: string[]) => request<{ sessions: SessionSummary[] }>('/api/sessions/reorder', { method: 'POST', body: json({ group, ids }) }),
    test: (payload: SessionTestPayload) => request<SessionTestResult>('/api/sessions/test', { method: 'POST', body: json(payload) }),
    trustHostKey: (id: string, payload: HostKeyPayload) => request<void>(`/api/sessions/${encoded(id)}/trust-hostkey`, { method: 'POST', body: json(payload) }),
    replaceHostKey: (id: string, payload: HostKeyPayload) => request<void>(`/api/sessions/${encoded(id)}/hostkey`, { method: 'PUT', body: json(payload) }),
    getHostKey: (id: string) => request<HostKeyResult>(`/api/sessions/${encoded(id)}/hostkey`),
    logs: (id: string, signal?: AbortSignal) => request<{ logs: SessionLog[] }>(`/api/sessions/${encoded(id)}/logs`, { signal }),
    downloadLog: (id: string, name: string) => request<Blob>(`/api/sessions/${encoded(id)}/logs/${encoded(name)}`, undefined, 'blob'),
    importAll: (payload: unknown) => request<ImportResult>('/api/sessions/import', { method: 'POST', body: json(payload) }),
    exportAll: (ids?: string[]) => request<SessionExport>(`/api/sessions/export${ids?.length ? `?ids=${encoded(ids.join(','))}` : ''}`),
  },
  preferences: {
    get: () => request<{ preferences: Record<string, unknown> }>('/api/preferences'),
    update: (preferences: Record<string, unknown>) => request<{ preferences: Record<string, unknown> }>('/api/preferences', { method: 'PUT', body: json(preferences) }),
  },
  quickCommands: {
    list: () => request<{ commands: unknown[] }>('/api/quick-commands'),
    create: (payload: unknown) => request<unknown>('/api/quick-commands', { method: 'POST', body: json(payload) }),
    update: (id: string, payload: unknown) => request<unknown>(`/api/quick-commands/${encoded(id)}`, { method: 'PUT', body: json(payload) }),
    remove: (id: string) => request<void>(`/api/quick-commands/${encoded(id)}`, { method: 'DELETE' }),
  },
  metrics: { get: (id: string, signal?: AbortSignal) => request<unknown>(`/api/sessions/${encoded(id)}/metrics`, { signal }) },
  groups: {
    list: () => request<{ groups: { name: string; count: number }[] }>('/api/groups'),
    rename: (from: string, to: string) => request<void>('/api/groups/rename', { method: 'POST', body: json({ from, to }) }),
    remove: (name: string, moveTo?: string) => request<void>('/api/groups/delete', { method: 'POST', body: json({ name, ...(moveTo ? { moveTo } : {}) }) }),
  },
  backup: {
    download: () => request<Blob>('/api/backup', undefined, 'blob'),
    restore: (payload: Backup, mode: 'merge' | 'replace' = 'merge') => request<{ restored: { sessions: number; quickCommands: number } }>('/api/backup/restore', { method: 'POST', body: json({ ...payload, mode, ...(mode === 'replace' ? { confirm: true } : {}) }) }),
  },
  commands: {
    batch: (sessionIds: string[] | { sessionIds: string[]; command: string; confirm: true }, command?: string, confirm = true) => {
      const body = Array.isArray(sessionIds) ? { sessionIds, command: command ?? '', confirm } : sessionIds
      return request<{ results: BatchResult[] }>('/api/commands/batch', { method: 'POST', body: json(body) })
    },
  },
  portforwards: {
    list: (sessionId: string, signal?: AbortSignal) => request<{ forwards: PortForward[] }>(`/api/portforwards?sessionId=${encoded(sessionId)}`, { signal }),
    create: (payload: PortForwardInput) => request<PortForward>('/api/portforwards', { method: 'POST', body: json(payload) }),
    stop: (id: string) => request<void>(`/api/portforwards/${encoded(id)}`, { method: 'DELETE' }),
  },
  transfers: {
    upload: async (sessionIdOrForm: string | FormData, remotePath?: string, file?: File) => {
      let body: FormData
      if (sessionIdOrForm instanceof FormData) {
        const upload = sessionIdOrForm.get('file')
        if (upload && typeof upload !== 'string' && upload.size > 64 * 1024 * 1024) throw new ApiError('invalid', '单文件不能超过 64MB', 422)
        body = sessionIdOrForm
      } else {
        if (file && file.size > 64 * 1024 * 1024) throw new ApiError('invalid', '单文件不能超过 64MB', 422)
        body = new FormData()
        body.append('sessionId', sessionIdOrForm); body.append('remotePath', remotePath ?? '')
        if (file) body.append('file', file)
      }
      return request<{ transferId: string }>('/api/transfers/upload', { method: 'POST', body })
    },
  },
  audit: { list: (limit = 50) => request<{ entries: AuditEntry[] }>(`/api/audit?limit=${encoded(String(limit))}`) },
}
