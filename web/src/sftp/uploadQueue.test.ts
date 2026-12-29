// SFTP 队列调度、传输进度和浏览器上传回归。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 用合成文件大小验证超过 32 位的计数，不分配多 GB 内存。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { setImmediate } from 'node:timers/promises'
import { UploadQueue, uploadBlocks, fingerprint, type QueueSource } from './uploadQueue.ts'

const size = 6 * 1024 ** 3
function source(name: string): QueueSource {
  return { sessionId: 'session', direction: 'upload', localPath: name, remotePath: `/frozen/${name}`, size, name }
}
const noop = () => {}
test('queue menu removes only selected history and requeues with a new identity', () => {
  const queue = new UploadQueue({ run: async () => ({ transferId: 'copy' }), cancel: noop, refresh: noop })
  const tasks = ['a', 'b'].map(id => ({ ...source(id), id, transferId: id, state: 'done', status: 'done', progress: 100, totalBytes: size, doneBytes: size }))
  queue.toggleProcessing()
  queue.reconcile(tasks)
  assert.equal(queue.repeat(['a']), 1)
  const pending = queue.getSnapshot().tasks.find(row => row.pending)!
  assert.notEqual(pending.id, 'a')
  assert.equal(pending.remotePath, '/frozen/a')
  queue.setPriority(pending.id, 2)
  queue.remove(['a', pending.id])
  queue.reconcile(tasks)
  assert.deepEqual(queue.getSnapshot().tasks.map(row => row.id), [pending.id, 'b'])
  assert.equal(queue.getSnapshot().tasks[0].priority, 2)
})
const unit = 4 * 1024 ** 2
const bytes = new Uint8Array(unit)
const image = new File([bytes, 'last'], 'large.iso', {lastModified: 10})
const browser = () => ({...source(image.name), file: image, size: image.size})
const ack = (offset: number, state = 'running') => ({uploadId: 'server', offset, size: image.size, state})

test('interrupted upload continues at confirmed server offset, including lost ACK and 409 resync', async () => {
  const item = browser()
  const offsets: number[] = []
  const inits: string[] = []
  const fake = {
    async initUpload(input) {
      inits.push(input.uploadId)
      return ack(inits.length < 3 ? 0 : unit)
    },
    async sendChunk(id, offset, data) {
      assert.equal(id, 'server')
      offsets.push(offset)
      if (offset === 0) {
        assert.equal(data.size, unit)
        if (offsets.length === 1) throw new Error('network')
        throw {status: 409}
      }
      assert.equal(await data.text(), 'last')
      return ack(image.size, 'done')
    }
  }
  const run = () => uploadBlocks(fake, item, 'client', new AbortController().signal, noop)
  await assert.rejects(run(), /network/)
  assert.deepEqual(await run(), {transferId: 'server'})
  assert.deepEqual(inits, [undefined, 'server', 'server'])
  assert.deepEqual(offsets, [0, 0, unit])
})

test('reselected file with identical sample and changed middle fails full prefix verification', async () => {
  const hash = await fingerprint(image)
  const changed = new File([bytes.slice(0, unit / 2), 'x', bytes.slice(unit / 2 + 1), 'last'], image.name, {lastModified: 10})
  assert.equal(await fingerprint(changed), hash)
  const prefixDigest = Buffer.from(await crypto.subtle.digest('SHA-256', await crypto.subtle.digest('SHA-256', bytes))).toString('hex')
  const checkpoint = {...ack(unit), prefixDigest, fingerprint: hash}
  const item = {...browser(), file: changed, checkpoint, verify: true}
  let sends = 0
  const run = () => uploadBlocks({initUpload: async () => checkpoint, sendChunk: async () => {
    sends++
    return ack(image.size, 'done')
  }}, item, 'client', new AbortController().signal, noop)
  await assert.rejects(run(), /文件与原上传不匹配/)
  assert.equal(sends, 0)
  item.file = image
  await run()
  assert.equal(sends, 1)
})

test('empty upload submits one empty block and waits for publication', async () => {
  const item = {...browser(), file: new File([], 'empty'), size: 0}
  let sends = 0
  await uploadBlocks({initUpload: async () => ({...ack(0), size: 0}), sendChunk: async (_, offset, body) => {
    assert.equal(offset, 0)
    assert.equal(body.size, 0)
    sends++
    return {...ack(0, 'done'), size: 0}
  }}, item, 'client', new AbortController().signal, noop)
  assert.equal(sends, 1)
})

test('browser pause keeps acknowledged bytes, resume keeps identity, cancel removes checkpoint', async () => {
  const controls: string[] = [], ids: string[] = []
  const queue = new UploadQueue({run: (item, id, signal) => new Promise((_, reject) => {
    ids.push(id)
    item.checkpoint = {...ack(unit), clientUploadId: id}
    signal.addEventListener('abort', () => reject(signal.reason))
  }), cancel: noop, refresh: noop, controlUpload: async (id, operation) => {
    assert.equal(id, 'server')
    controls.push(operation)
    return ack(unit, operation === 'pause' ? 'paused' : 'canceled')
  }})
  queue.enqueue([browser()])
  queue.pause(ids[0])
  await setImmediate()
  assert.equal(queue.getSnapshot().tasks[0].state, 'paused')
  assert.equal(queue.getSnapshot().tasks[0].doneBytes, unit)
  queue.resume(ids[0])
  assert.deepEqual(ids, [ids[0], ids[0]])
  queue.cancel(ids[0])
  await setImmediate()
  assert.deepEqual(controls, ['pause', 'cancel'])
  assert.equal(queue.getSnapshot().tasks[0].state, 'canceled')
})

test('cancel after losing init response recovers the checkpoint by client ID and requests cleanup', async () => {
  const calls = []
  let clientUploadId
  const queue = new UploadQueue({run: async (item, id) => {
    item.initializing = true
    clientUploadId = id
    throw new Error('network')
  }, cancel: noop, refresh: noop,
  listUploads: async () => ({uploads: [{...ack(0), clientUploadId}]}),
  controlUpload: async (id, action) => { calls.push([id, action]); return ack(0, 'canceled') }})
  queue.enqueue([browser()])
  await setImmediate()
  assert.equal(queue.getSnapshot().tasks[0].state, 'paused')
  queue.cancel(clientUploadId)
  await setImmediate()
  assert.deepEqual(calls, [['server', 'cancel']])
  assert.equal(queue.getSnapshot().tasks[0].state, 'canceled')
})

test('restored uploads require reselect and copy jobs resume using original server ID', async () => {
  const calls = []
  const queue = new UploadQueue({run: async () => ({transferId: 'copy'}), cancel: noop, refresh: noop,
    control: async (id, action) => { calls.push([id, action]) }})
  queue.restore([{...browser(), ...ack(unit), clientUploadId: 'restored'}])
  assert.equal(queue.getSnapshot().tasks[0].reselect, true)
  queue.enqueue([source('copy')])
  await setImmediate()
  const task = queue.getSnapshot().tasks[1]
  queue.pause(task.id)
  queue.reconcile([{...task, id: 'copy', state: 'paused', resumable: true, error: 'interrupted'}])
  queue.resume(task.id)
  assert.deepEqual(calls, [['copy', 'pause'], ['copy', 'resume']])
  assert.equal(queue.getSnapshot().tasks.length, 2)
})

test('paused queue honors order, waits for terminal state and preserves clear across REST refresh', async () => {
  const calls: string[] = []
  const queue = new UploadQueue({run: async item => {
    calls.push(item.remotePath)
    return { transferId: item.name }
  }, cancel: noop, refresh: noop})
  queue.toggleProcessing()
  queue.enqueue([source('a.iso'), source('b.iso')])
  queue.setPriority(queue.getSnapshot().tasks[1].id, 1)
  assert.deepEqual(calls, [])
  queue.toggleProcessing()
  await setImmediate()
  assert.deepEqual(calls, ['/frozen/b.iso'])
  const done = { ...queue.getSnapshot().tasks[1], id: 'b.iso', state: 'done' as const, status: 'done' as const, doneBytes: size }
  queue.reconcile([done])
  assert.deepEqual(calls, ['/frozen/b.iso', '/frozen/a.iso'])
  queue.clear('done')
  queue.reconcile([done])
  assert.deepEqual(queue.getSnapshot().tasks.map(row => row.name), ['a.iso'])
})

test('cancel before registration waits for the server ID and session teardown drops pending submissions', async () => {
  const canceled: string[] = []
  let submissions = 0
  const queue = new UploadQueue({run: async () => {
    submissions++
    return { transferId: 'server' }
  }, cancel: id => canceled.push(id), refresh: noop})
  queue.enqueue([source('one'), source('two')])
  queue.cancel(queue.getSnapshot().tasks[0].id)
  await setImmediate()
  assert.deepEqual(canceled, ['server'])
  assert.equal(submissions, 1)
  queue.dispose()
  assert.deepEqual(queue.getSnapshot().tasks, [])
  assert.equal(submissions, 1)
})

test('browser progress is provisional, reconciles by client ID and never merges same-name files', async () => {
  const queue = new UploadQueue({run: (_, __, signal, progress) => new Promise((_, reject) => {
    progress(size)
    signal.addEventListener('abort', () => reject(new Error('abort')))
  }), cancel: noop, refresh: noop})
  const file = new File([], 'image.iso')
  queue.enqueue([{...source(file.name), file}, {...source(file.name), file}])
  const first = queue.getSnapshot().tasks[0]
  assert.equal(first.state, 'running')
  assert.equal(first.doneBytes, size)
  queue.reconcile([{ ...first, id: 'server', transferId: 'server', clientUploadId: first.id, doneBytes: size / 2 }])
  assert.equal(queue.getSnapshot().tasks.length, 2)
  assert.equal(queue.getSnapshot().tasks[0].progress, 50)
  queue.stopAll()
  await setImmediate()
  assert.deepEqual(queue.getSnapshot().tasks.map(row => row.state), ['canceled', 'canceled'])
  queue.toggleProcessing()
  queue.retry(first.id)
  assert.equal(queue.getSnapshot().tasks[2].state, 'queued')
  assert.equal(queue.getSnapshot().tasks[2].remotePath, '/frozen/image.iso')
  queue.clear('failed')
  assert.equal(queue.getSnapshot().tasks.length, 1)
})

test('invalid names never reach transport, failed submissions do not block subsequent files', async () => {
  const calls: string[] = []
  const queue = new UploadQueue({run: async source => {
    calls.push(source.name)
    if (source.name === 'failed') throw new Error('disk full')
    return { transferId: 'success' }
  }, cancel: noop, refresh: noop})
  queue.enqueue([source('../unsafe'), source('failed'), {...source('ok'), file: new File([], 'ok')}])
  await setImmediate()
  assert.deepEqual(calls, ['failed', 'ok'])
  assert.deepEqual(queue.getSnapshot().tasks.map(row => row.state), ['failed', 'failed', 'done'])
  assert.equal(queue.getSnapshot().tasks[1].error, 'disk full')
})
