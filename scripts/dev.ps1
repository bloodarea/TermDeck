# TermDeck 开发脚本（Windows PowerShell）：后端热重启 + 前端 Vite dev server
# 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
# 雷点：后端默认只监听 127.0.0.1:49467，前端 5173 通过 Vite 代理转发，不要在两处各改一个端口。
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot

Start-Process -FilePath 'go' -ArgumentList @('run', './cmd/termdeck') -WorkingDirectory $root -WindowStyle Minimized
Write-Host '后端已在最小化窗口启动：http://127.0.0.1:49467/api/health' -ForegroundColor Green

Push-Location (Join-Path $root 'web')
try {
  if (!(Test-Path 'node_modules')) { npm install }
  npm run dev
} finally {
  Pop-Location
}
