// 参数传输的路径、目录索引和预览只读回归。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { remoteParameter, uploadIndex } from './agentTransfer.ts'
import { prepareDrop } from './dropModel.ts'

test('Agent 远程参数支持绝对路径和当前目录相对路径，拒绝越界段', () => {
  assert.equal(remoteParameter('/srv', './docs/a.txt'), '/srv/docs/a.txt')
  assert.equal(remoteParameter('/srv', '/opt/'), '/opt')
  assert.equal(remoteParameter('/', '.'), '/')
  for (const path of ['../bad', '/foo/../bar', 'C:\\tmp', '']) assert.throws(() => remoteParameter('/srv', path))
})

test('Agent 复用后端上传清单和只读预览，确认前不创建目录', async () => {
  const local = uploadIndex([
    { localPath: 'base/project', directory: true, size: 0 },
    { localPath: 'base/project/empty', directory: true, size: 0 },
    { localPath: 'base/project/doc.txt', directory: false, size: 23 },
  ])
  const result = await prepareDrop({ sessionId: 's', side: 'local', paths: [local.source] }, {
    sessionId: 's', remotePath: '/opt', localPath: '.', signal: new AbortController().signal,
    list: async (side, path) => side === 'local' ? local.list(path) : [],
    mkdir: async () => assert.fail('unexpected mkdir'),
  }, true)
  assert.deepEqual(result.folders, ['/opt/project', '/opt/project/empty'])
  assert.equal(result.sources[0].remotePath, '/opt/project/doc.txt')
  assert.equal(result.sources[0].localPath, 'base/project/doc.txt')
  assert.equal(result.sources[0].size, 23)
})

test('Agent 下载参数保留远端源和本地目标，预览无写入', async () => {
  const result = await prepareDrop({ sessionId: 's', side: 'remote', paths: [remoteParameter('/srv', 'docs')] }, {
    sessionId: 's', remotePath: '/srv', localPath: 'dest', signal: new AbortController().signal,
    list: async (side, path) => side === 'local' ? [] : path === '/srv' ? [{ name: 'docs', isDir: true, size: 0 }] : [{ name: 'a', isDir: false, size: 1 }],
    mkdir: async () => assert.fail('unexpected mkdir'),
  }, true)
  assert.deepEqual(result.folders, ['dest/docs'])
  assert.equal(result.sources[0].localPath, 'dest/docs/a')
  assert.equal(result.sources[0].remotePath, '/srv/docs/a')
})
