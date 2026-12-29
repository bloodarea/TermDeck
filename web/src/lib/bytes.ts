// 1024 进制的字节与速率显示；每次除以 1024，直到数值小于 1024 或到最大单位。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']

export function formatBytes1024(value: number | null | undefined): string {
  if (value == null || !Number.isFinite(value)) return '—'
  const sign = value < 0 ? '-' : ''
  let size = Math.abs(value)
  let unit = 0
  while (size >= 1024 && unit < units.length - 1) {
    size /= 1024
    unit++
  }
  if (unit === 0) return `${sign}${Math.round(size)} B`
  // 按数量级保留最多两位小数并去掉尾零，例如 1.33 GB、459 MB。
  const digits = size < 10 ? 2 : size < 100 ? 1 : 0
  let text = digits > 0 ? size.toFixed(digits) : String(Math.round(size))
  if (text.includes('.')) text = text.replace(/0+$/, '').replace(/\.$/, '')
  return `${sign}${text} ${units[unit]}`
}

export function formatSpeed(bytesPerSecond: number | null | undefined): string {
  if (bytesPerSecond == null || !Number.isFinite(bytesPerSecond) || bytesPerSecond < 0) return '—'
  return `${formatBytes1024(bytesPerSecond)}/s`
}
