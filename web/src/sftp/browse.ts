// 同步浏览和只读搜索共用的路径规则。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 本地根为 .，远程根为 /。绝不把对侧绝对路径直接作为本地路径。
export function displayLocal(root: string, relative: string) {
  if (!root || root === '.') return relative
  const sep = root.includes('\\') ? '\\' : '/'
  return root.replace(/[\\/]$/, '') + sep + (relative === '.' ? '' : relative.replaceAll('/', sep))
}

export function relativeLocal(root: string, input: string) {
  const native = root.includes('\\')
  const base = root.replaceAll('\\', '/').replace(/\/$/, '') + '/'
  let value = input.replaceAll('\\', '/')
  const fold = (v: string) => native ? v.toLowerCase() : v
  if (root && root !== '.' && fold(value + '/').startsWith(fold(base))) value = value.slice(base.length)
  // Leave out-of-root absolute paths intact for the store's validation.
  return value.replace(/\/+$/, '') || (value.startsWith('/') ? '/' : '.')
}

export function counterpart(path: string, from: string, to: string): string | null {
  const segments = (value: string) => value.split('/').filter(part => part && part !== '.')
  const base = segments(from), next = segments(path)
  if (path.startsWith('/') !== from.startsWith('/') || /[\\\x00-\x1f]/.test(path) || next.includes('..')) return null
  if (!base.every((part, index) => next[index] === part)) return null
  const result = [...segments(to), ...next.slice(base.length)].join('/')
  return to.startsWith('/') ? '/' + result : result || '.'
}

type Item = { name: string; path: string; isDir: boolean }
export function uploadDestination(root: string, item: { relative: string; localPath: string; size: number }) {
  const parts = item.relative.split('/')
  if (parts.some(part => !part || part === '.' || part === '..' || /[\\\x00-\x1f]/.test(part))) throw new Error('文件路径无效')
  return { name: parts.at(-1)!, remotePath: root.replace(/\/$/, '') + '/' + item.relative, localPath: item.localPath, size: item.size }
}
export async function searchTree(root: string, text: string, list: (path: string) => Promise<Item[]>, signal: AbortSignal) {
  const paths = [root], visited = new Set<string>(), hits: Item[] = []
  const query = text.trim().toLowerCase()
  let skipped = 0
  while (paths.length && visited.size < 200 && hits.length < 500) {
    signal.throwIfAborted()
    const dir = paths.shift()!
    if (visited.has(dir)) continue
    visited.add(dir)
    let items: Item[]
    try { items = await list(dir) } catch (error) {
      if (dir === root || signal.aborted) throw error
      skipped++
      continue
    }
    for (const item of items) {
      if (!item.name || item.name === '.' || item.name === '..' || item.name.includes('/')) continue
      if (item.name.toLowerCase().includes(query)) hits.push(item)
      if (hits.length >= 500) return { hits, skipped, limited: true }
      if (item.isDir && paths.length < 200) paths.push(item.path)
    }
  }
  return { hits, skipped, limited: paths.length > 0 }
}
