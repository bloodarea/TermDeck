// 快捷键解析单测：只验证纯函数，不依赖 DOM。
import test from 'node:test'
import assert from 'node:assert/strict'
import { matchShortcut, shortcutDescriptions, shortcutSpecs } from './shortcuts.ts'

const base = { ctrlKey: false, metaKey: false, altKey: false, shiftKey: false }

test('Ctrl 组合命中全局动作', () => {
  assert.equal(matchShortcut({ ...base, key: 'k', ctrlKey: true }), 'commands')
  assert.equal(matchShortcut({ ...base, key: ',', ctrlKey: true }), 'settings')
  assert.equal(matchShortcut({ ...base, key: 'F', ctrlKey: true, shiftKey: true }), 'sftp')
  assert.equal(matchShortcut({ ...base, key: 'l', ctrlKey: true, shiftKey: true }), 'clear')
})

test('macOS 的 Cmd 与 Ctrl 等价', () => {
  assert.equal(matchShortcut({ ...base, key: 'k', metaKey: true }), 'commands')
})

test('Alt+Shift 组合接管标签与新建', () => {
  assert.equal(matchShortcut({ ...base, key: 'n', altKey: true, shiftKey: true }), 'newSession')
  assert.equal(matchShortcut({ ...base, key: 'b', altKey: true, shiftKey: true }), 'toggleSidebar')
  assert.equal(matchShortcut({ ...base, key: 'w', altKey: true, shiftKey: true }), 'closeTab')
  assert.equal(matchShortcut({ ...base, key: 'ArrowRight', altKey: true, shiftKey: true }), 'nextTab')
  assert.equal(matchShortcut({ ...base, key: 'ArrowLeft', altKey: true, shiftKey: true }), 'prevTab')
})

test('不抢占终端控制键与浏览器保留键', () => {
  // 终端输入必须留给远端 PTY
  assert.equal(matchShortcut({ ...base, key: 'c', ctrlKey: true }), null)
  assert.equal(matchShortcut({ ...base, key: 'z', ctrlKey: true }), null)
  assert.equal(matchShortcut({ ...base, key: 'Tab', ctrlKey: true }), null)
  assert.equal(matchShortcut({ ...base, key: 'w', ctrlKey: true }), null)
  assert.equal(matchShortcut({ ...base, key: 'n', ctrlKey: true }), null)
  // 单独的 Alt 字母是 readline 的常用组合
  assert.equal(matchShortcut({ ...base, key: 'b', altKey: true }), null)
})

test('输入法组合与按键重复不触发', () => {
  assert.equal(matchShortcut({ ...base, key: 'k', ctrlKey: true, isComposing: true }), null)
  assert.equal(matchShortcut({ ...base, key: 'k', ctrlKey: true, repeat: true }), null)
})

test('注册表是唯一文案来源且没有重复按键', () => {
  const keys = shortcutSpecs.map((spec) => spec.keys)
  assert.equal(new Set(keys).size, keys.length)
  assert.equal(shortcutDescriptions.length, shortcutSpecs.length)
  for (const description of shortcutDescriptions) {
    assert.equal(description.includes('：'), true)
  }
})
