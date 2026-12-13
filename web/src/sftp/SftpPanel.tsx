// SFTP 双栏外壳：按本地/远程分栏，数据和右键操作可由调用方注入。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 未提供数据时从当前 SFTP 状态读取；不注入演示条目。
import SftpPane from './SftpPane'
import type { SftpContextMenuHandler, SftpEntry } from './SftpPane'
import '../styles/sftp.css'

export interface SftpPanelProps {
  localEntries?: SftpEntry[]
  remoteEntries?: SftpEntry[]
  onContextMenu?: SftpContextMenuHandler
}

export default function SftpPanel({ localEntries, remoteEntries, onContextMenu }: SftpPanelProps) {
  return (
    <div className="sftp-panel" data-testid="sftp-panel">
      <SftpPane pane="local" entries={localEntries} onContextMenu={onContextMenu} />
      <SftpPane pane="remote" entries={remoteEntries} onContextMenu={onContextMenu} />
    </div>
  )
}
