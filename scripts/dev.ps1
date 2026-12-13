# TermDeck 开发脚本（Windows PowerShell）：后端热重启 + 前端 Vite dev server
# 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
# 雷点：
#   1. 后端默认只监听 127.0.0.1:49467，前端 5173 通过 Vite 代理转发，不要在两处各改一个端口。
#   2. 开发期反复热重启，后端默认开浏览器会每次弹标签页；这里给子进程临时设 TERMDECK_NO_BROWSER=1，
#      本脚本所在 shell 的原有取值在启动后立刻还原，界面请直接看 Vite 的 5173。
#   3. 源码布局本身也不会自动打开浏览器：既要 core\termdeck-core.exe + TermDeck.exe 的安装包布局，
#      静态目录还必须是安装包的 app\（bin\TermDeck.exe + bin\core\ 这种 bin 布局界面仍指向仓库 web\dist，
#      同样不弹）。这里的 TERMDECK_NO_BROWSER=1 只是双保险：即使以后从 bin\ 里跑也保持安静。
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot

$noBrowserPrev = $env:TERMDECK_NO_BROWSER
$env:TERMDECK_NO_BROWSER = '1'
try {
  Start-Process -FilePath 'go' -ArgumentList @('run', './cmd/termdeck') -WorkingDirectory $root -WindowStyle Minimized
} finally {
  # 子进程在创建时已继承环境变量，这里还原父 shell 的现场。
  if ($null -eq $noBrowserPrev) {
    Remove-Item Env:\TERMDECK_NO_BROWSER -ErrorAction SilentlyContinue
  } else {
    $env:TERMDECK_NO_BROWSER = $noBrowserPrev
  }
}
Write-Host '后端已在最小化窗口启动：http://127.0.0.1:49467/api/health' -ForegroundColor Green

Push-Location (Join-Path $root 'web')
try {
  if (!(Test-Path 'node_modules')) { npm install }
  npm run dev
} finally {
  Pop-Location
}
