// SFTP 与服务端本地根 API；传输由后端执行，transport 可注入离线测试。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 本地路径是服务端根内路径，不是浏览器或用户桌面路径。
import { request } from './api'

export type SftpSide = 'local' | 'remote'
export interface FileEntry { name: string; path: string; isDir: boolean; size: number; modTime: string; mode: string; owner?: string; group?: string }
export interface DirectoryResult { path: string; entries: FileEntry[] }
export type TransferState = 'queued' | 'running' | 'done' | 'failed' | 'canceled'
export interface TransferProgress { transferId: string; direction?: 'upload' | 'download'; doneBytes: number; totalBytes: number; state: TransferState; error?: string }
export interface TransferRecord extends TransferProgress { sessionId?: string; localPath?: string; remotePath?: string; createdAt?: string; updatedAt?: string }
export interface TransferInput { sessionId: string; direction: 'upload' | 'download'; localPath: string; remotePath: string; overwrite?: boolean }
export interface DeleteResult { deleted: number; failed: { path: string; error: string }[] }
export type SftpTransport = <T>(path: string, init?: Parameters<typeof request>[1]) => Promise<T>

export function createSftpApi(transport: SftpTransport = request) {
  const base = (side: SftpSide, sessionId: string) => side === 'local' ? '/api/local' : `/api/sessions/${encodeURIComponent(sessionId)}/sftp`
  const post = <T>(path: string, body: unknown) => transport<T>(path, { method: 'POST', body: JSON.stringify(body) })
  return {
    list: (side: SftpSide, sessionId: string, path: string) => transport<DirectoryResult>(`${base(side, sessionId)}/list?path=${encodeURIComponent(path)}`),
    mkdir: (side: SftpSide, sessionId: string, path: string) => post<void>(`${base(side, sessionId)}/mkdir`, { path }),
    rename: (side: SftpSide, sessionId: string, from: string, to: string) => post<void>(`${base(side, sessionId)}/rename`, { from, to }),
    copy: (side: SftpSide, sessionId: string, from: string, to: string, recursive = false) => post<{ copied: { from: string; to: string }[] }>(`${base(side, sessionId)}/copy`, { from, to, recursive }),
    chmod: (side: SftpSide, sessionId: string, path: string, mode: string) => post<void>(`${base(side, sessionId)}/chmod`, { path, mode }),
    delete: (side: SftpSide, sessionId: string, paths: string[], recursive: boolean) => post<DeleteResult>(`${base(side, sessionId)}/delete`, { paths, recursive }),
    read: (side: SftpSide, sessionId: string, path: string) => transport<{ path: string; content: string }>(`${base(side, sessionId)}/read?path=${encodeURIComponent(path)}`),
    write: (side: SftpSide, sessionId: string, path: string, content: string) => transport<void>(`${base(side, sessionId)}/write`, { method: 'PUT', body: JSON.stringify({ path, content }) }),
    createTransfer: (input: TransferInput) => post<{ transferId: string; state: TransferState }>('/api/transfers', input),
    listTransfers: (sessionId: string) => transport<{ transfers: TransferRecord[] }>(`/api/transfers?sessionId=${encodeURIComponent(sessionId)}`),
    cancelTransfer: (id: string) => transport<{ state: TransferState }>(`/api/transfers/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  }
}
export const sftpApi = createSftpApi()
export type SftpApi = ReturnType<typeof createSftpApi>
