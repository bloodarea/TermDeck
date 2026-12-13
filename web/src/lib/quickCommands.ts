// 快捷命令 REST 与发送：写操作由后端鉴权，发送只复用当前终端 WS 通道。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 不保存到浏览器；命令发送失败不得声称执行成功。
import { request } from './api'

export interface QuickCommand { id: string; name: string; command: string; group: string; sortOrder: number }
export type QuickCommandWrite = Omit<QuickCommand, 'id'>
const path = (id: string) => `/api/quick-commands/${encodeURIComponent(id)}`
const listeners = new Set<() => void>()
let pendingWrite: Promise<unknown> | null = null
export const subscribeQuickCommands = (listener: () => void) => { listeners.add(listener); return () => { listeners.delete(listener) } }
function mutate<T>(operation: Promise<T>): Promise<T> {
  pendingWrite = operation
  return operation.then((result) => { listeners.forEach((listener) => listener()); return result })
    .finally(() => { if (pendingWrite === operation) pendingWrite = null })
}
export const quickCommandsAPI = {
  list: async (signal?: AbortSignal) => {
    // A dialog reopened during save must not read the pre-save list.
    if (pendingWrite) await pendingWrite.catch(() => {})
    return request<{ commands: QuickCommand[] }>('/api/quick-commands', { method: 'GET', signal })
  },
  create: (command: QuickCommandWrite) => mutate(request<{ command: QuickCommand }>('/api/quick-commands', { method: 'POST', body: JSON.stringify(command) })),
  update: (id: string, command: QuickCommandWrite) => mutate(request<{ command: QuickCommand }>(path(id), { method: 'PUT', body: JSON.stringify(command) })),
  remove: (id: string) => mutate(request<void>(path(id), { method: 'DELETE' })),
}
interface CommandTarget {
  activeTabId: string | null
  tabs: { id: string }[]
  connectionStates: Record<string, string>
  sendInput: (tabId: string, data: string) => boolean
}
export function sendQuickCommand(command: string, workspace: CommandTarget, tabId = workspace.activeTabId): boolean {
  if (!command.trim() || !tabId || !workspace.tabs.some((tab) => tab.id === tabId) || workspace.connectionStates[tabId] !== 'connected') return false
  return workspace.sendInput(tabId, `${command}\r`)
}
