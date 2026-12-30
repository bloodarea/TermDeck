// 验证传输队列表头顺序和文本对齐规则。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
import test from 'node:test'
import assert from 'node:assert/strict'
import { queueColumns, transferStateLabels } from './queueModel.ts'

test('传输队列把速度单列放在大小前面，文件列左对齐，其余列居中', () => {
  assert.deepEqual(queueColumns.map(column => column.title), ['服务器/本地文件', '方向', '远程文件', '速度', '大小', '优先级', '状态'])
  const speedIndex = queueColumns.findIndex(column => column.title === '速度')
  const sizeIndex = queueColumns.findIndex(column => column.title === '大小')
  assert.equal(speedIndex + 1, sizeIndex)
  assert.deepEqual(queueColumns.filter(column => column.align === 'start').map(column => column.title), ['服务器/本地文件', '远程文件'])
  assert.ok(queueColumns.filter(column => column.title !== '服务器/本地文件' && column.title !== '远程文件').every(column => column.align === 'center'))
})

test('传输状态标签覆盖等待、运行、暂停、完成、失败和取消', () => {
  assert.deepEqual(transferStateLabels, {
    queued: '等待中', running: '传输中', paused: '已暂停', done: '已完成', failed: '失败', canceled: '已取消',
  })
})
