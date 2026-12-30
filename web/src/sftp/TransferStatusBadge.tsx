// 传输任务的带色状态标签，统一用于队列和顶部传输预览。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
import { useT } from '../lib/i18n'
import { transferStateLabels, type TransferStateKey } from './queueModel'
import './transfer-status.css'

export default function TransferStatusBadge({ state, testId }: { state: TransferStateKey; testId?: string }) {
  const t = useT()
  return <span className={`transfer-status-badge is-${state}`} data-testid={testId}>{t(transferStateLabels[state])}</span>
}
