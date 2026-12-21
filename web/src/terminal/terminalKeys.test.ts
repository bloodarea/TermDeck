// 终端按键接管单测：复制/粘贴组合命中，普通控制键必须放行。
import test from 'node:test'
import assert from 'node:assert/strict'
import { matchTerminalKey } from './terminalKeys.ts'

const base = { type: 'keydown', ctrlKey: false, metaKey: false, altKey: false, shiftKey: false }

test('Ctrl+Shift+C / V 由终端接管', () => {
  assert.equal(matchTerminalKey({ ...base, key: 'C', ctrlKey: true, shiftKey: true }), 'copy')
  assert.equal(matchTerminalKey({ ...base, key: 'v', ctrlKey: true, shiftKey: true }), 'paste')
  assert.equal(matchTerminalKey({ ...base, key: 'c', metaKey: true, shiftKey: true }), 'copy')
})

test('普通控制键与远端 readline 组合不被吞掉', () => {
  assert.equal(matchTerminalKey({ ...base, key: 'c', ctrlKey: true }), null)
  assert.equal(matchTerminalKey({ ...base, key: 'v', ctrlKey: true }), null)
  assert.equal(matchTerminalKey({ ...base, key: 'f', ctrlKey: true }), null)
  assert.equal(matchTerminalKey({ ...base, key: 'l', ctrlKey: true }), null)
  assert.equal(matchTerminalKey({ ...base, key: 'c', altKey: true, shiftKey: true }), null)
  assert.equal(matchTerminalKey({ ...base, type: 'keyup', key: 'c', ctrlKey: true, shiftKey: true }), null)
})
