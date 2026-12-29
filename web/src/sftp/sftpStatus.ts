// SFTP 状态栏的连接状态与传输活动派生，不持有界面状态。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
export type SftpConnectionTone = 'connected' | 'connecting' | 'disconnected' | 'error'

export function sftpConnectionState(input: { loadingRemote: boolean; remoteError: string | null; detached: boolean; sessionId: string }): SftpConnectionTone {
  if (input.loadingRemote) return 'connecting'
  if (!input.sessionId || input.detached) return 'disconnected'
  if (input.remoteError) return 'error'
  return 'connected'
}

export function sftpTransferActivity(tasks: readonly { direction?: 'upload' | 'download'; state: string }[]) {
  return {
    download: tasks.some(task => task.direction === 'download' && task.state === 'running'),
    upload: tasks.some(task => task.direction === 'upload' && task.state === 'running'),
  }
}

export function sftpTransferPreview<T extends { state: string }>(tasks: readonly T[], limit = 5) {
  const activeStates = new Set(['queued', 'running', 'paused'])
  const active = tasks.filter(task => activeStates.has(task.state))
  const recent = tasks.filter(task => !activeStates.has(task.state)).slice().reverse()
  return { activeCount: active.length, items: [...active, ...recent].slice(0, limit) }
}
