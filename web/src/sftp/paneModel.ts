// 双栏文件列表的路径、筛选、排序、选择及统计。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 上级目录仅用于导航，不参与选中、比较与文件统计。
import type { SftpEntry } from './sftpStore'

export type SortColumn = 'name' | 'size' | 'type' | 'modified' | 'perms' | 'owner'
export type FileSort = { key: SortColumn; ascending: boolean }
const names = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })
export const byName = (a: SftpEntry, b: SftpEntry) => names.compare(a.name, b.name)
export const ownerGroup = (entry: SftpEntry) => [entry.owner, entry.group].filter(Boolean).join(' / ')
export const fileExtension = (entry: SftpEntry) => {
  const dot = entry.name.lastIndexOf('.')
  return entry.type === 'file' && dot > 0 ? entry.name.slice(dot + 1).toUpperCase() : ''
}

export function pathChain(path: string) {
  const chain = [path.startsWith('/') ? '/' : '.']
  for (const name of path.split('/')) {
    if (!name || name === '.') continue
    const parent = chain[chain.length - 1]
    chain.push(parent === '/' ? `/${name}` : parent === '.' ? name : `${parent}/${name}`)
  }
  return chain
}

export function listRows(entries: SftpEntry[], showHidden: boolean, filters: string[], sort: FileSort) {
  const terms = filters.filter(Boolean).map(value => value.toLocaleLowerCase())
  const visible = entries.filter(row => row.name !== '..' && row.name !== '.' && (showHidden || !row.name.startsWith('.')) &&
    (!terms.length || terms.every(term => row.name.toLocaleLowerCase().includes(term))))
  const value = (row: SftpEntry) => {
    if (sort.key === 'type') return row.type + fileExtension(row)
    if (sort.key === 'owner') return ownerGroup(row)
    return String(row[sort.key])
  }
  return visible.sort((a, b) => {
    if ((a.type === 'folder') !== (b.type === 'folder')) return a.type === 'folder' ? -1 : 1
    const delta = sort.key === 'size' ? a.size - b.size : sort.key === 'modified'
      ? Date.parse(a.modified) - Date.parse(b.modified) : names.compare(value(a), value(b))
    return (delta || byName(a, b)) * (sort.ascending ? 1 : -1)
  })
}

export function selectPaths(rows: SftpEntry[], current: Set<string>, path: string, anchor: string | null, multi: boolean, range: boolean) {
  const next = multi ? new Set(current) : new Set<string>()
  const start = range ? rows.findIndex(entry => entry.path === anchor) : -1
  const end = rows.findIndex(entry => entry.path === path)
  if (end < 0) return next
  if (start >= 0) {
    for (let i = Math.min(start, end); i <= Math.max(start, end); i++) next.add(rows[i].path)
  } else if (next.has(path)) next.delete(path)
  else next.add(path)
  return next
}

export function summarizeRows(rows: SftpEntry[]) {
  let dirs = 0, bytes = 0
  for (const row of rows) {
    if (row.type === 'folder') dirs++
    else bytes += row.size
  }
  return { files: rows.length - dirs, dirs, bytes }
}

export function difference(row: SftpEntry, peers: Map<string, SftpEntry>) {
  const peer = peers.get(row.name)
  if (!peer) return 'missing'
  if (peer.type !== row.type || (row.type !== 'folder' && row.size !== peer.size)) return 'different'
  return ''
}
