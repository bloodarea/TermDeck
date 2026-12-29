// 文件栏路径、排序、过滤、范围选择、对比和统计测试。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
import test from 'node:test'
import assert from 'node:assert/strict'
import { difference, fileExtension, listRows, pathChain, selectPaths, summarizeRows } from './paneModel.ts'
import type { SftpEntry } from './sftpStore.ts'

const file = (name: string, size = 0, type: SftpEntry['type'] = 'file'): SftpEntry => ({ name, path: `/${name}`, size, type, perms: '', modified: '' })
const rows = [file('archive', 4096, 'folder'), file('release2.ISO', 2 ** 33), file('release10.iso', 18), file('.hidden', 1)]

test('root and deep chains keep the server-local and remote namespaces separate', () => {
  assert.deepEqual(pathChain('.'), ['.'])
  assert.deepEqual(pathChain('./cache/log'), ['.', 'cache', 'cache/log'])
  assert.deepEqual(pathChain('/'), ['/'])
  assert.deepEqual(pathChain('/tmp/.cache/'), ['/', '/tmp', '/tmp/.cache'])
})
test('name and size ordering keep directories first, skip navigation rows, leave source intact', () => {
  const entries = [...rows, file('..', 0, 'folder')]
  assert.deepEqual(listRows(entries, false, [], { key: 'name', ascending: true }), rows.slice(0, 3))
  assert.deepEqual(listRows(entries, false, [], { key: 'size', ascending: true }), [rows[0], rows[2], rows[1]])
  assert.deepEqual(listRows(entries, true, [], { key: 'size', ascending: false }), rows)
  assert.equal(entries.length, 5)
  assert.equal(entries[1].name, 'release2.ISO')
})
test('toolbar filter and in-pane search compose and case is ignored', () => {
  assert.deepEqual(listRows(rows, true, ['.iso', '10'], { key: 'name', ascending: false }), [rows[2]])
  assert.equal(fileExtension(rows[2]), 'ISO')
  assert.equal(fileExtension(rows[3]), '')
})
test('Shift selects in reverse order and Ctrl toggles a single entry without mutating prior selection', () => {
  const prior = new Set([rows[3].path])
  const range = selectPaths(rows, prior, rows[1].path, rows[3].path, false, true)
  assert.deepEqual([...range], rows.slice(1).map(row => row.path))
  const toggled = selectPaths(rows, range, rows[2].path, null, true, false)
  assert.deepEqual([...toggled], [rows[1].path, rows[3].path])
  assert.equal(prior.size, 1)
  assert.equal(range.size, 3)
  assert.deepEqual([...selectPaths(rows, toggled, '/..', null, false, false)], [])
})
test('Ctrl+Shift preserves selected items outside the range and missing anchors degrade to a single click', () => {
  const prior = new Set([rows[0].path])
  const range = selectPaths(rows, prior, rows[2].path, rows[3].path, true, true)
  assert.deepEqual([...range], [rows[0].path, rows[2].path, rows[3].path])
  assert.deepEqual([...selectPaths(rows, prior, rows[2].path, '/gone', false, true)], [rows[2].path])
})
test('byte totals ignore directories and preserve sizes above 4 GiB', () => {
  assert.deepEqual(summarizeRows(rows), { files: 3, dirs: 1, bytes: 2 ** 33 + 19 })
  assert.deepEqual(summarizeRows([]), { files: 0, dirs: 0, bytes: 0 })
})
test('comparison distinguishes missing names and type or size mismatch, ignoring directory inode sizes', () => {
  const peers = new Map(rows.map(row => [row.name, row]))
  assert.equal(difference(file('archive', 0, 'folder'), peers), '')
  assert.equal(difference(file('archive', 4096), peers), 'different')
  assert.equal(difference(file('release10.iso', 42), peers), 'different')
  assert.equal(difference(file('release10.iso', 18), peers), '')
  assert.equal(difference(file('new'), peers), 'missing')
})
