// Agent 的路径参数与只读清单转换。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 上传仅使用后端返回的根内路径，按父级索引以免逐个目录再次请求本地文件清单。
export type PlanItem = { localPath: string; directory: boolean; size: number }
export function remoteParameter(base: string, input: string) {
  const raw = input.trim()
  if (!raw || /[\\\x00-\x1f]/.test(raw) || raw.split('/').includes('..')) throw new Error('无效的远程路径')
  const path = raw.startsWith('/') ? raw : `${base}/${raw}`
  return '/' + path.split('/').filter(part => part && part !== '.').join('/')
}

export function uploadIndex(items: PlanItem[]) {
  const index = new Map<string, { name: string; isDir: boolean; size: number }[]>()
  if (!items.length) throw new Error('未找到可传输的文件或目录')
  for (const { localPath, directory, size } of items) {
    const separator = localPath.lastIndexOf('/')
    const parent = separator < 0 ? '.' : localPath.slice(0, separator)
    const children = index.get(parent) ?? []
    children.push({ name: localPath.slice(separator + 1), isDir: directory, size })
    index.set(parent, children)
  }
  return { source: items[0].localPath, list: (path: string) => index.get(path) ?? [] }
}
