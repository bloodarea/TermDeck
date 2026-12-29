// 传输速度采样测试。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
import test from 'node:test'
import assert from 'node:assert/strict'
import { nextTransferSpeed, MIN_SAMPLE_MS } from './transferSpeed.ts'

test('speed is only reported while running and needs an initial sample', () => {
  assert.equal(nextTransferSpeed(undefined, false, 100, 0), undefined)
  assert.deepEqual(nextTransferSpeed(undefined, true, 0, 1000), { bytes: 0, at: 1000, bps: 0 })
})

test('speed waits for the sample window and then reports bytes per second', () => {
  const first = nextTransferSpeed(undefined, true, 0, 1000)!
  const early = nextTransferSpeed(first, true, 100, 1100)
  assert.deepEqual(early, first)
  const measured = nextTransferSpeed(early, true, 1024 ** 2, 1300)
  const instant = 1024 ** 2 / 0.3
  assert.equal(measured?.bps, instant)
  assert.deepEqual(measured, { bytes: 1024 ** 2, at: 1300, bps: instant })
})

test('speed smooths later samples and resets on regression', () => {
  let sample = nextTransferSpeed({ bytes: 0, at: 0, bps: 1000 }, true, 2000, MIN_SAMPLE_MS)
  assert.equal(sample?.bps, 1000 * 0.7 + (2000 / (MIN_SAMPLE_MS / 1000)) * 0.3)
  sample = nextTransferSpeed({ bytes: 5000, at: 500, bps: 1000 }, true, 500, 900)
  assert.equal(sample?.bps, 0)
  assert.equal(nextTransferSpeed(sample, false, 900, 1200), undefined)
})
