# TermDeck 构建脚本（Windows PowerShell）
# 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
# 雷点：
#   1. 先构建前端再构建后端，保证程序同目录带可托管的静态产物。
#   2. 产出两个可执行文件：TermDeck.exe（薄启动器，几乎不变）与 core\termdeck-core.exe（引擎，升级替换它）。
#      这样后续自动更新只换 core 和 app，不用动用户快捷方式指向的 TermDeck.exe。
#   3. 统一用 -s -w 剥掉符号与调试信息，exe 明显更小；排查崩溃需要符号时临时去掉该参数重建。
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$ldflags = '-s -w'

Write-Host '==> 构建前端' -ForegroundColor Cyan
Push-Location (Join-Path $root 'web')
try {
  if (!(Test-Path 'node_modules')) { npm install }
  npm run build
} finally {
  Pop-Location
}

Write-Host '==> 构建后端（引擎 + 启动器）' -ForegroundColor Cyan
Push-Location $root
try {
  $bin = Join-Path $root 'bin'
  if (!(Test-Path $bin)) { New-Item -ItemType Directory -Path $bin | Out-Null }
  New-Item -ItemType Directory -Path (Join-Path $bin 'core') -Force | Out-Null

  go build -trimpath -ldflags $ldflags -o (Join-Path $bin 'TermDeck.exe') ./cmd/launcher
  go build -trimpath -ldflags $ldflags -o (Join-Path $bin 'core\termdeck-core.exe') ./cmd/termdeck

  foreach ($f in @('TermDeck.exe', 'core\termdeck-core.exe')) {
    $p = Join-Path $bin $f
    $mb = [math]::Round((Get-Item $p).Length / 1MB, 2)
    Write-Host ("    {0,-28} {1} MB" -f $f, $mb) -ForegroundColor DarkGray
  }
  Write-Host "完成：$bin" -ForegroundColor Green
} finally {
  Pop-Location
}