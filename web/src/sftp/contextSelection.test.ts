// 覆盖文件列表右键批量传输的范围及快照行为。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { contextSelection } from './contextSelection.ts'

const file = { name: 'a', path: 'a', type: 'file' }
const folder = { name: 'dir', path: 'dir', type: 'folder' }
const parent = { name: '..', path: '.', type: 'folder' }

test('右键选中行时保留文件和目录的可见选区及顺序', () => {
  const selected = [folder, file]
  const snapshot = contextSelection({ ...file }, selected)
  selected.length = 0
  assert.deepEqual(snapshot, [folder, file])
})

test('右键未选中行仅传该行，父目录和空白处不会误传旧选区', () => {
  assert.deepEqual(contextSelection(folder, [file]), [folder])
  assert.deepEqual(contextSelection(file, [parent, file]), [file])
  assert.deepEqual(contextSelection(parent, [file]), [])
  assert.deepEqual(contextSelection(null, [file]), [])
})
