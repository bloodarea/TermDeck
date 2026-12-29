// 原生目录下载的用户授权、递归目标、流式传输和失败清理测试。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 使用内存句柄，不读写开发机目录。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { bindNativeTargets, chooseDirectory, saveNativeDownload } from './nativeDownload.ts'
import type { QueueSource } from './uploadQueue.ts'

class Folder {
  name: string
  dirs = new Map<string, Folder>()
  files = new Map<string, File>()
  constructor(name: string) { this.name = name }
  async getDirectoryHandle(name: string, options: { create?: boolean } = {}) {
    if (this.files.has(name)) throw new DOMException('', 'TypeMismatchError')
    if (!this.dirs.has(name)) {
      if (!options.create) throw new DOMException('', 'NotFoundError')
      this.dirs.set(name, new Folder(name))
    }
    return this.dirs.get(name)!
  }
  async getFileHandle(name: string, options: { create?: boolean } = {}): Promise<FileSystemFileHandle> {
    if (this.dirs.has(name)) throw new DOMException('', 'TypeMismatchError')
    if (!this.files.has(name)) {
      if (!options.create) throw new DOMException('', 'NotFoundError')
      this.files.set(name, new File([], name))
    }
    const folder = this
    const chunks: Uint8Array[] = []
    return {
      name, getFile: async () => folder.files.get(name)!,
      isSameEntry: async other => other.name === name,
      createWritable: async () => ({
        write: async value => { chunks.push(value) }, abort: async () => {},
        close: async () => { folder.files.set(name, new File(chunks, name)) },
      }),
    } as unknown as FileSystemFileHandle
  }
  async removeEntry(name: string) { this.files.delete(name) }
}

const source = (overrides: Partial<QueueSource> = {}): QueueSource => ({
  sessionId: 'session', direction: 'download', localPath: 'a.txt', remotePath: '/remote/a.txt', name: 'a.txt', size: 5, ...overrides,
})
const signal = () => new AbortController().signal

test('原生选择器不可用时提示参数化下载，用户取消选择不报错', async () => {
  await assert.rejects(chooseDirectory({}), /参数化下载/)
  assert.equal(await chooseDirectory({ showDirectoryPicker: async () => { throw new DOMException('', 'AbortError') } }), undefined)
  const picked = new Folder('picked') as unknown as FileSystemDirectoryHandle
  assert.equal(await chooseDirectory({ showDirectoryPicker: async () => picked }), picked)
})

test('原生保存目标保留递归目录、空目录和文件层级', async () => {
  const root = new Folder('root')
  const original = source({ localPath: 'folder/a.txt', deviceId: undefined } as Partial<QueueSource>)
  const plan = await bindNativeTargets(root, ['folder', 'folder/empty'], [original], signal())
  assert.equal(plan[0].localPath, 'root/folder/a.txt')
  assert.equal(plan[0].nativeFolder, root.dirs.get('folder'))
  assert.ok(root.dirs.get('folder')!.dirs.has('empty'))
  root.dirs.get('folder')!.files.set('a.txt', new File(['old'], 'a.txt'))
  await assert.rejects(bindNativeTargets(root, ['folder'], [original], signal()), /目标已存在/)
})

test('流式下载按块报告进度并写入完整文件，拒绝短流和异常长度并清理', async () => {
  const root = new Folder('dest') as unknown as FileSystemDirectoryHandle
  const folder = root as unknown as Folder
  const handle = source({ nativeFolder: root })
  const progress: number[] = []
  const ok = async () => new Response(new Uint8Array([104, 101, 108, 108, 111]), { status: 200, headers: { 'Content-Length': '5' } })
  await saveNativeDownload(handle, signal(), n => progress.push(n), ok)
  assert.equal(await folder.files.get('a.txt')!.text(), 'hello')
  assert.equal(progress.at(-1), 5)
  folder.files.delete('a.txt')
  await assert.rejects(saveNativeDownload(handle, signal(), () => {}, async () => new Response('hi', { headers: { 'Content-Length': '5' } })), /不完整/)
  assert.equal(folder.files.has('a.txt'), false)
  await assert.rejects(saveNativeDownload(handle, signal(), () => {}, async () => new Response('hello', { headers: { 'Content-Length': '2' } })), /大小已改变/)
  assert.equal(folder.files.has('a.txt'), false)
  folder.files.set('a.txt', new File(['keep'], 'a.txt'))
  await assert.rejects(saveNativeDownload(handle, signal(), () => {}, ok), /目标已存在/)
  assert.equal(await folder.files.get('a.txt')!.text(), 'keep')
})
