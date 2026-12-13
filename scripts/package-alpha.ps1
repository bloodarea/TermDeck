# TermDeck alpha 打包脚本（Windows PowerShell）
# 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
# 雷点：
#   1. 目录结构按运维的使用习惯组织：双击 TermDeck.exe 即启动并自动开浏览器，包内不放 ps1/cmd 脚本。
#   2. 更新单元必须分开：TermDeck.exe（启动器，几乎不变）/ core\（引擎）/ app\（界面）。改界面只换 app，升级引擎只换 core。
#   3. 文档里的截图引用要重写成包内相对路径 images/，否则 md 里的图片全断。
#   4. 版本号只有这一处来源，改版本时同步 internal/api 的 Version 常量与 CHANGELOG。
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$version = '0.1.0-alpha.2'
$name = "TermDeck-$version-Windows-x64"
$stage = Join-Path $root "dist\$name"
$zip = Join-Path $root "dist\$name.zip"

Write-Host '==> 构建前端与后端' -ForegroundColor Cyan
& (Join-Path $PSScriptRoot 'build.ps1')

Write-Host '==> 组装发布目录' -ForegroundColor Cyan
if (Test-Path $stage) { Remove-Item -Recurse -Force $stage }
New-Item -ItemType Directory -Path $stage | Out-Null

# 1) 启动器：双击它
Copy-Item (Join-Path $root 'bin\TermDeck.exe') (Join-Path $stage 'TermDeck.exe')

# 2) 引擎：单独一个文件夹，升级时整体替换
$core = Join-Path $stage 'core'
New-Item -ItemType Directory -Path $core | Out-Null
Copy-Item (Join-Path $root 'bin\core\termdeck-core.exe') $core

# 3) 界面：app/ 与 exe 同级，只改界面时替换这个文件夹即可
$app = Join-Path $stage 'app'
New-Item -ItemType Directory -Path $app | Out-Null
Copy-Item (Join-Path $root 'web\dist\*') $app -Recurse

# 4) 组件清单：给后续自动更新用（记录版本与各组件位置）
$manifest = [ordered]@{
  product    = 'TermDeck'
  version    = $version
  channel    = 'alpha'
  platform   = 'windows-x64'
  launcher   = 'TermDeck.exe'
  core       = 'core/termdeck-core.exe'
  ui         = 'app'
  data       = 'data'
  generatedAt = (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')
}
$json = $manifest | ConvertTo-Json -Depth 4
[System.IO.File]::WriteAllText((Join-Path $stage 'version.json'), $json, (New-Object System.Text.UTF8Encoding($false)))

# 5) 一键说明：纯文本，双击用记事本就能看
Copy-Item (Join-Path $PSScriptRoot 'dist\先看这里-使用说明.txt') $stage

# 6) 文档：markdown 手册 + 截图，图片路径改写为包内相对路径
$docs = Join-Path $stage '文档'
$images = Join-Path $docs 'images'
New-Item -ItemType Directory -Path $docs | Out-Null
New-Item -ItemType Directory -Path $images | Out-Null
Copy-Item (Join-Path $root 'docs\assets\screenshots\*.png') $images
$map = @{
  'docs\user-guide\usage.md'        = '使用手册.md'
  'docs\user-guide\faq.md'          = '常见问题.md'
  'docs\user-guide\installation.md' = '安装与部署.md'
}
foreach ($src in $map.Keys) {
  $text = Get-Content (Join-Path $root $src) -Raw -Encoding UTF8
  $text = $text -replace '\.\./assets/screenshots/', 'images/'
  $dest = Join-Path $docs $map[$src]
  [System.IO.File]::WriteAllText($dest, $text, (New-Object System.Text.UTF8Encoding($false)))
}
Copy-Item (Join-Path $root 'CHANGELOG.md') (Join-Path $docs '更新日志.md')
Copy-Item (Join-Path $root 'LICENSE') (Join-Path $docs '许可协议.txt')

# 7) 安全闸：发布目录里绝不允许出现运行期数据（数据库 / 保险库密钥 / 初始口令明文）
foreach ($leak in @('data', 'initial-admin.txt', 'vault.key')) {
  if (Test-Path (Join-Path $stage $leak)) {
    throw "发布目录出现运行期数据 $leak（可能是在 dist 目录里直接运行过引擎），已中止打包，请先清空 $stage"
  }
}

# 8) 打包
Write-Host '==> 压缩' -ForegroundColor Cyan
if (Test-Path $zip) { Remove-Item -Force $zip }
Compress-Archive -Path (Join-Path $stage '*') -DestinationPath $zip -CompressionLevel Optimal

$size = [math]::Round((Get-Item $zip).Length / 1MB, 1)
Write-Host "完成：$zip（$size MB）" -ForegroundColor Green
Write-Host '解压后双击 TermDeck.exe 即可，无需安装。' -ForegroundColor Gray
