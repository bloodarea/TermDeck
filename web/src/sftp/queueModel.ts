// SFTP 队列表格的列顺序和文本对齐规则。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
export type QueueColumn = { title: string; align: 'start' | 'center' }

// File path columns stay left-aligned; direction, speed, size, priority and status are centered.
export const queueColumns: QueueColumn[] = [
  { title: '服务器/本地文件', align: 'start' },
  { title: '方向', align: 'center' },
  { title: '远程文件', align: 'start' },
  { title: '速度', align: 'center' },
  { title: '大小', align: 'center' },
  { title: '优先级', align: 'center' },
  { title: '状态', align: 'center' },
]
