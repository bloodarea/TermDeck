// 管理文件队列拖放反馈，冻结释放位置对应的会话和目标目录。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 切换会话或卸载时停止扫描，不向其他连接提交已捕获任务。
import { useEffect, useRef, useState, type DragEvent } from 'react'
import { errorMessage } from '../lib/api'
import { sftpApi } from '../lib/sftp'
import { useSftpContext } from './sftpStore'
import type { TransferQueue } from './useTransferQueue'
import { captureDrop, dragDirection, prepareDrop } from './dropModel'

export function useQueueDrop(queue: Pick<TransferQueue, 'enqueueSources'>) {
  const store = useSftpContext()
  const [dragging, setDragging] = useState<ReturnType<typeof dragDirection>>(null)
  const [scanning, setScanning] = useState(false)
  const [error, setError] = useState('')
  const current = useRef<AbortController | null>(null)
  useEffect(() => {
    function reset() { setDragging(null) }
    window.addEventListener('dragend', reset)
    window.addEventListener('drop', reset)
    const unsubscribe = store.subscribe((state, previous) => {
      if (state.detached || state.sessionId !== previous.sessionId) {
        current.current?.abort(); reset(); setError('')
      }
    })
    return () => {
      window.removeEventListener('dragend', reset)
      window.removeEventListener('drop', reset)
      unsubscribe(); current.current?.abort(); current.current = null
    }
  }, [store])
  function onDragOver(event: DragEvent) {
    const direction = dragDirection(event.dataTransfer)
    if (!direction) return
    event.preventDefault()
    const { sessionId, detached } = store.getState()
    const blocked = !sessionId || detached || current.current
    event.dataTransfer.dropEffect = blocked ? 'none' : 'copy'
    setDragging(blocked ? null : direction)
  }
  async function onDrop(event: DragEvent) {
    if (!dragDirection(event.dataTransfer)) return
    event.preventDefault(); setDragging(null)
    if (current.current) return
    const { sessionId, detached, localPath, remotePath } = store.getState()
    if (!sessionId || detached) { setError('远程站点未连接'); return }
    const controller = new AbortController()
    current.current = controller
    setScanning(true); setError('')
    try {
      const drop = captureDrop(event.dataTransfer)
      const result = await prepareDrop(drop, {
        sessionId, localPath, remotePath, signal: controller.signal,
        list: async (side, path) => (await sftpApi.list(side, sessionId, path, controller.signal)).entries ?? [],
        mkdir: (side, path) => sftpApi.mkdir(side, sessionId, path),
      })
      if (controller.signal.aborted || store.getState().sessionId !== sessionId) return
      if (result.sources.length) queue.enqueueSources(result.sources)
      if (result.folders.length && !store.getState().loading[result.side]) void store.getState().refresh(result.side)
    } catch (cause) {
      if (!controller.signal.aborted) setError(errorMessage(cause))
    } finally {
      if (current.current === controller) { current.current = null; setScanning(false) }
    }
  }
  function onDragLeave(event: DragEvent) {
    if (!(event.relatedTarget instanceof Node) || !event.currentTarget.contains(event.relatedTarget)) setDragging(null)
  }
  return { dragging, scanning, error, clearError: () => setError(''), dropProps: { onDragEnter: onDragOver, onDragOver, onDragLeave, onDrop } }
}
