// Vite 配置：开发期把 /api 与 /ws 代理到 Go 后端，生产期由 Go 托管 web/dist。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：代理目标端口必须与后端 config.Default 的 Listen 保持一致，改一处要同步另一处。
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

const backend = 'http://127.0.0.1:49467'

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      '/api': { target: backend, changeOrigin: true },
      '/ws': { target: backend, ws: true, changeOrigin: true },
    },
  },
  build: {
    outDir: 'dist',
    sourcemap: false,
  },
})
