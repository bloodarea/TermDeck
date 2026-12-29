// SFTP 状态栏优先显示连接过程，并正确标记运行中的双向传输。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
import assert from 'node:assert/strict'
import test from 'node:test'
import { sftpConnectionState, sftpTransferActivity, sftpTransferPreview } from './sftpStatus.ts'

test('状态栏连接态区分加载、断开、错误和已连接', () => {
  const base = { loadingRemote: false, remoteError: null, detached: false, sessionId: 'session' }
  assert.equal(sftpConnectionState(base), 'connected')
  assert.equal(sftpConnectionState({ ...base, loadingRemote: true }), 'connecting')
  assert.equal(sftpConnectionState({ ...base, detached: true }), 'disconnected')
  assert.equal(sftpConnectionState({ ...base, sessionId: '' }), 'disconnected')
  assert.equal(sftpConnectionState({ ...base, remoteError: '读取失败' }), 'error')
})

test('状态栏只把运行中的任务标为当前上传或下载', () => {
  assert.deepEqual(sftpTransferActivity([
    { direction: 'download', state: 'running' },
    { direction: 'upload', state: 'queued' },
    { direction: 'upload', state: 'running' },
  ]), { download: true, upload: true })
  assert.deepEqual(sftpTransferActivity([{ direction: 'download', state: 'paused' }, { direction: 'upload', state: 'done' }]), { download: false, upload: false })
})

test('工具按钮预览优先活动任务，再补最近记录并限条数', () => {
  const tasks = [
    { id: 'done', state: 'done' }, { id: 'pause', state: 'paused' }, { id: 'failed', state: 'failed' },
    { id: 'run', state: 'running' }, { id: 'queued', state: 'queued' }, { id: 'old', state: 'canceled' },
  ]
  assert.deepEqual(sftpTransferPreview(tasks, 4), { activeCount: 3, items: [tasks[1], tasks[3], tasks[4], tasks[5]] })
  assert.deepEqual(sftpTransferPreview([], 4), { activeCount: 0, items: [] })
})
