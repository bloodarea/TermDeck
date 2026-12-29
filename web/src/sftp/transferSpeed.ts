// 根据任务已确认字节的相邻采样估算实时传输速度（字节/秒）。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 只在 running 状态输出；采样窗口不足 MIN_SAMPLE_MS 时保留上一次采样，避免小间隔抖动。
export interface TransferSpeedSample {
  bytes: number
  at: number
  bps: number
}

export const MIN_SAMPLE_MS = 250
const SMOOTHING = 0.3

export function nextTransferSpeed(
  previous: TransferSpeedSample | undefined,
  running: boolean,
  doneBytes: number,
  at: number,
): TransferSpeedSample | undefined {
  if (!running || !Number.isFinite(doneBytes)) return undefined
  if (!previous || doneBytes < previous.bytes) return { bytes: doneBytes, at, bps: 0 }
  if (doneBytes === previous.bytes) return previous
  const elapsed = at - previous.at
  if (!(elapsed >= MIN_SAMPLE_MS)) return previous
  const instant = (doneBytes - previous.bytes) / (elapsed / 1000)
  const bps = previous.bps > 0 ? previous.bps * (1 - SMOOTHING) + instant * SMOOTHING : instant
  return { bytes: doneBytes, at, bps }
}
