// 验证双侧同步边界和目录搜索中止。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
import test from 'node:test'
import assert from 'node:assert/strict'
import { counterpart, searchTree, uploadDestination, displayLocal, relativeLocal } from './browse.ts'

test('本地路径显示原生地址，绝对路径跳转按目录边界匹配', () => {
  const root = 'F:\\工作\\local'
  assert.equal(displayLocal(root, '.'), root + '\\')
  assert.equal(displayLocal(root, 'Sample/images'), root + '\\Sample\\images')
  assert.equal(relativeLocal(root, 'f:/工作/local/Sample/images/'), 'Sample/images')
  assert.equal(relativeLocal(root, root), '.')
  assert.equal(relativeLocal(root, 'F:/工作/local2/file'), 'F:/工作/local2/file')
  assert.equal(relativeLocal('/srv/local', '/srv/local/sub'), 'sub')
  assert.equal(displayLocal('/', 'sub'), '/sub')
})

test('递归上传保留目录并单独提取队列文件名', () => {
  const input = { relative: 'folder/sub/image.iso', localPath: 'home/folder/sub/image.iso', size: 8 * 2 ** 30 }
  assert.deepEqual(uploadDestination('/data/', input), { name: 'image.iso', localPath: input.localPath, size: input.size, remotePath: '/data/folder/sub/image.iso' })
  assert.throws(() => uploadDestination('/', { ...input, relative: '../escape' }))
})

test('同步浏览仅映射锚点内的相对段', () => {
  assert.equal(counterpart('/srv/中文/a', '/srv', 'iso'), 'iso/中文/a')
  assert.equal(counterpart('iso/file', 'iso', '/'), '/file')
  assert.equal(counterpart('.', '.', '/opt'), '/opt')
  assert.equal(counterpart('/', '/', '.'), '.')
  for (const path of ['/srv2/a', '/srv/../etc', '/srv/a\\b', 'srv/a']) assert.equal(counterpart(path, '/srv', '.'), null)
})
test('搜索跳过不可读子目录和重复路径，支持中止', async () => {
  const abort = new AbortController()
  const list = async (path: string) => {
    if (path === '/no') throw Error('denied')
    return [{ name: 'no', isDir: true, path: '/no' }, { name: 'loop', isDir: true, path: '/' }, { name: 'A.ISO', isDir: false, path: '/A.ISO' }]
  }
  const result = await searchTree('/', 'iso', list, abort.signal)
  assert.equal(result.hits.length, 1)
  assert.equal(result.skipped, 1)
  abort.abort()
  await assert.rejects(searchTree('/', 'iso', list, abort.signal), { name: 'AbortError' })
})
