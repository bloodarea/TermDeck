// 1024 进制格式化测试。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
import test from 'node:test'
import assert from 'node:assert/strict'
import { formatBytes1024, formatSpeed } from './bytes.ts'

test('formatBytes1024 steps by 1024 and never jumps before the value is divisible', () => {
  assert.equal(formatBytes1024(0), '0 B')
  assert.equal(formatBytes1024(1023), '1023 B')
  assert.equal(formatBytes1024(1024), '1 KB')
  assert.equal(formatBytes1024(1536), '1.5 KB')
  assert.equal(formatBytes1024(1024 * 1024), '1 MB')
  assert.equal(formatBytes1024(4 * 1024 * 1024), '4 MB')
  assert.equal(formatBytes1024(1024 * 1024 - 1), '1024 KB')
  assert.equal(formatBytes1024(1024 ** 3 * 1.33), '1.33 GB')
  assert.equal(formatBytes1024(1024 ** 2 * 459), '459 MB')
  assert.equal(formatBytes1024(1024 ** 4), '1 TB')
  assert.equal(formatBytes1024(null), '—')
})

test('formatSpeed uses 1024-based units per second', () => {
  assert.equal(formatSpeed(0), '0 B/s')
  assert.equal(formatSpeed(1024), '1 KB/s')
  assert.equal(formatSpeed(0.65 * 1024 ** 2), '666 KB/s')
  assert.equal(formatSpeed(1.33 * 1024 ** 2), '1.33 MB/s')
  assert.equal(formatSpeed(undefined), '—')
})
