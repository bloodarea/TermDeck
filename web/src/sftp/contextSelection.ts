// 文件列表的右键与拖动使用相同的可见选区。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 右键落在选区外时仅对当前行操作，不能等 React 更新选区后再取值。
export function contextSelection<T extends { path: string; name: string }>(row: T | null, selection: readonly T[]): T[] {
  if (!row || row.name === '..') return []
  if (!selection.some(item => item.path === row.path)) return [row]
  return selection.filter(item => item.name !== '..')
}
