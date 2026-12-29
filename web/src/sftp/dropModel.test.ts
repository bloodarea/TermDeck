// 拖放入队验证：浏览器批次、方向、冲突、隔离与目录边界。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
import assert from 'node:assert/strict'
import test from 'node:test'
import { beginDrag, captureDrop, dragDirection, prepareDrop } from './dropModel.ts'

const folder = (name: string) => ({ name, isDir: true, size: 0 })
const file = (name: string) => ({ name, isDir: false, size: 37 })
test('原生目录选择器保留空目录和分块上传的源文件', async () => {
  const src = new File(['hello'], 'a.txt')
  const dest = target()
  const plan = await prepareDrop({entries: [{kind:'directory',name:'source',async *values(){
    yield {kind:'directory' as const,name:'empty',async *values(){}}
    yield {kind:'file' as const,getFile:async()=>src}
  }}]}, dest)
  assert.deepEqual(dest.created, ['remote:/home/source','remote:/home/source/empty'])
  assert.equal(plan.sources[0].file, src)
  assert.equal(plan.sources[0].remotePath, '/home/source/a.txt')
})
function target(entries: Record<string, { name: string; isDir: boolean; size: number; symlink?: boolean }[]> = {}) {
  const created: string[] = []
  const controller = new AbortController()
  return { sessionId: 's1', localPath: 'local', remotePath: '/home', signal: controller.signal,
    created, controller,
    list: async (side: string, path: string) => entries[`${side}:${path}`] ?? [],
    mkdir: async (side: string, path: string) => { created.push(`${side}:${path}`) },
  }
}
function nativeFolder(name: string, batches: FileSystemEntry[][]): FileSystemEntry {
  return { name, isDirectory: true, isFile: false, createReader: () => ({
    readEntries: (success: (result: FileSystemEntry[]) => void) => success(batches.shift() ?? []),
  }) } as unknown as FileSystemDirectoryEntry
}
function nativeFile(name: string): FileSystemEntry {
  return { name, isDirectory: false, isFile: true, file: (success: (result: File) => void) => success(new File(['abc'], name)) } as unknown as FileSystemFileEntry
}

test('系统拖放在事件内捕获所有项目，分批遍历目录并保留空目录与原始文件', async () => {
  const entries = [nativeFolder('图像', [[nativeFolder('empty', [])], [nativeFile('one.iso')], [nativeFile('two.iso')]]), nativeFile('a')]
  let accessible = true
  const transfer = { types: ['Files'], items: entries.map(entry => ({ kind: 'file', webkitGetAsEntry: () => { assert.ok(accessible); return entry } })) } as unknown as DataTransfer
  assert.equal(dragDirection(transfer), 'upload')
  const drop = captureDrop(transfer)
  accessible = false
  const dest = target()
  const { sources } = await prepareDrop(drop, dest)
  assert.deepEqual(dest.created, ['remote:/home/图像', 'remote:/home/图像/empty'])
  assert.deepEqual(sources.map(s => s.remotePath), ['/home/图像/one.iso', '/home/图像/two.iso', '/home/a'])
  assert.equal(await sources[0].file?.text(), 'abc')
  assert.ok(sources.every(s => s.size === 3 && s.direction === 'upload' && s.sessionId === 's1'))
})
test('原生多文件回退不丢失空文件，单独拖入空目录会创建目标', async () => {
  const transfer = { types: ['Files'], files: [new File([], 'empty'), new File(['x'], 'full')] } as unknown as DataTransfer
  assert.deepEqual((await prepareDrop(captureDrop(transfer), target())).sources.map(s => s.size), [0, 1])
  const dest = target()
  const result = await prepareDrop({ entries: [nativeFolder('empty', [])] }, dest)
  assert.deepEqual(dest.created, ['remote:/home/empty'])
  assert.equal(result.sources.length, 0)
})
test('双栏拖动仅接受当前页面的一次性标识，拒绝跨会话', async () => {
  const data = new Map<string, string>()
  const transfer = { get types() { return [...data.keys()] }, setData: (k: string, v: string) => data.set(k, v), getData: (k: string) => data.get(k) } as unknown as DataTransfer
  beginDrag(transfer, 'other', 'remote', ['/file'])
  assert.equal(dragDirection(transfer), 'download')
  const drop = captureDrop(transfer)
  assert.throws(() => captureDrop(transfer), /失效/)
  await assert.rejects(prepareDrop(drop, target()), /同一会话/)
})
test('从远端拖动混合选区下载到本地子目录，保留空目录', async () => {
  const dest = target({ 'remote:/': [file('abc'), folder('dir')], 'remote:/dir': [file('xyz'), folder('empty')] })
  const result = await prepareDrop({ sessionId: 's1', side: 'remote', paths: ['/abc', '/dir'] }, dest)
  assert.deepEqual(dest.created, ['local:local/dir', 'local:local/dir/empty'])
  assert.deepEqual(result.sources.map(s => [s.direction, s.remotePath, s.localPath]), [['download', '/abc', 'local/abc'], ['download', '/dir/xyz', 'local/dir/xyz']])
})
test('从本地站点拖放目录时复用目标已有文件夹，源根不成为目标的一部分', async () => {
  const dest = target({ 'local:folder': [folder('src')], 'local:folder/src': [file('doc')], 'remote:/home': [folder('src')] })
  const result = await prepareDrop({ sessionId: 's1', side: 'local', paths: ['folder/src'] }, dest)
  assert.deepEqual(dest.created, [])
  assert.equal(result.sources[0].localPath, 'folder/src/doc')
  assert.equal(result.sources[0].remotePath, '/home/src/doc')
  assert.equal(result.sources[0].direction, 'upload')
})
test('命名冲突、链接、越界和取消扫描均不写入任何新目录', async () => {
  const dest = target({ 'remote:/home': [file('taken')], 'local:.': [{ ...file('link'), symlink: true }] })
  await assert.rejects(prepareDrop({ entries: [nativeFolder('new', []), nativeFile('taken')] }, dest), /已存在/)
  await assert.rejects(prepareDrop({ entries: [nativeFile('a'), nativeFile('a')] }, dest), /重复/)
  await assert.rejects(prepareDrop({ sessionId: 's1', side: 'local', paths: ['link'] }, dest), /符号链接/)
  for (const path of ['../escape', '.tmp/part', '/root', 'C:/windows', '..', '.']) {
    await assert.rejects(prepareDrop({ sessionId: 's1', side: 'local', paths: [path] }, dest))
  }
  dest.controller.abort()
  await assert.rejects(prepareDrop({ entries: [nativeFolder('empty', [])] }, dest), { name: 'AbortError' })
  assert.deepEqual(dest.created, [])
})
test('预览递归下载不创建目录，确认后才建立目录', async () => {
  const dest = target({'remote:/': [folder('reports')], 'remote:/reports': [file('a')]})
  const request = {sessionId:'s1', side:'remote' as const, paths:['/reports']}
  const plan = await prepareDrop(request, dest, true)
  assert.equal(plan.sources[0].localPath, 'local/reports/a')
  assert.deepEqual(dest.created, [])
  await prepareDrop(request, dest)
  assert.deepEqual(dest.created, ['local:local/reports'])
})
