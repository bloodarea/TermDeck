// 读取服务端本地根目录，供站点输入框和底栏共用同一绝对路径。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 路径只用于显示，越界校验仍由后端完成。
import { useEffect, useState } from 'react'
import { request } from '../lib/api'

export function useLocalRoot(sessionId: string, enabled: boolean) {
  const [root, setRoot] = useState('')
  useEffect(() => {
    setRoot('')
    if (!enabled || !sessionId) return
    const controller = new AbortController()
    void request<{ root: string }>('/api/local/upload-plan', {
      method: 'POST', body: JSON.stringify({ sessionId, path: '' }), signal: controller.signal,
    }).then(result => { if (!controller.signal.aborted) setRoot(result.root) }).catch(() => {})
    return () => controller.abort()
  }, [enabled, sessionId])
  return root
}
