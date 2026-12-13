# TermDeck alpha 打包脚本（Windows PowerShell）
# 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
# 雷点：
#   1. 目录结构按运维的使用习惯组织：双击 TermDeck.exe 即启动并自动开浏览器，包内不放 ps1/cmd 脚本。
#   2. 更新单元必须分开：TermDeck.exe（启动器，几乎不变）/ core\（引擎）/ app\（界面）。改界面只换 app，升级引擎只换 core。
#   3. 文档里的截图引用要重写成包内相对路径 images/，否则 md 里的图片全断。
#   4. 版本号以本文件为准，但发布前会强制校验 web/package.json 与 internal/api 的 Version 常量，
#      三者不一致直接中止——界面、引擎、包名各说一个版本是最难排查的漂移。
#   5. 发布产物必须成对：zip 与 SHA256SUMS 一起上传。下载校验只能证明「传输没坏」，
#      不能证明「发布方没被篡改」；真正的真实性要靠发布签名（见 docs/internal/update-pipeline.md）。
param(
  [string]$MinLauncherVersion = '',
  [switch]$Publish
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$version = '0.1.1-alpha.2'
$name = "TermDeck-$version-Windows-x64"
$stage = Join-Path $root "dist\$name"
$zip = Join-Path $root "dist\$name.zip"

Write-Host '==> 校验版本号一致' -ForegroundColor Cyan
$pkgVersion = (Get-Content (Join-Path $root 'web\package.json') -Raw | ConvertFrom-Json).version
if ($pkgVersion -ne $version) {
  throw "版本不一致：package-alpha.ps1=$version，web\package.json=$pkgVersion。请先统一。"
}
$apiSource = Get-Content (Join-Path $root 'internal\api\server.go') -Raw
if ($apiSource -notmatch ('const Version = "' + [regex]::Escape($version) + '"')) {
  throw "版本不一致：internal\api\server.go 的 Version 常量不是 $version。请先统一。"
}
# 数据库结构版本与启动器契约版本从源码解析，不在这里再抄一份。
$storeSource = Get-Content (Join-Path $root 'internal\store\store.go') -Raw
if ($storeSource -notmatch 'const SchemaVersion = (\d+)') {
  throw '无法从 internal\store\store.go 解析 SchemaVersion。'
}
$dataVersion = [int]$Matches[1]
$launcherSource = Get-Content (Join-Path $root 'cmd\launcher\main.go') -Raw
if ($launcherSource -notmatch 'var Version = "([^"]+)"') {
  throw '无法从 cmd\launcher\main.go 解析 Version。'
}
$launcherVersion = $Matches[1]
if ([string]::IsNullOrWhiteSpace($MinLauncherVersion)) { $MinLauncherVersion = $launcherVersion }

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
  product            = 'TermDeck'
  version            = $version
  channel            = 'alpha'
  platform           = 'windows-x64'
  # dataVersion：包内数据库结构版本。引擎只会应用「新包 dataVersion <= 本机 SchemaVersion」的更新，
  # 需要迁移结构的大版本必须先走带备份的人工升级，不允许就地覆盖。
  dataVersion        = $dataVersion
  # minLauncherVersion：本包要求的最低启动器契约版本，过旧的外壳会直接拒装。
  minLauncherVersion = $MinLauncherVersion
  launcher           = 'TermDeck.exe'
  core               = 'core/termdeck-core.exe'
  ui                 = 'app'
  data               = 'data'
  generatedAt        = (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')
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

# 9) 校验资产：SHA256SUMS 必须和 zip 成对上传；下载方据此判断「有没有传坏」。
Write-Host '==> 生成 SHA256SUMS' -ForegroundColor Cyan
$sums = Join-Path $root 'dist\SHA256SUMS'
$zipHash = (Get-FileHash -Algorithm SHA256 -Path $zip).Hash.ToLowerInvariant()
$zipFile = Split-Path -Leaf $zip
[System.IO.File]::WriteAllText($sums, "$zipHash  $zipFile`n", (New-Object System.Text.UTF8Encoding($false)))

$size = [math]::Round((Get-Item $zip).Length / 1MB, 1)
Write-Host "完成：$zip（$size MB）" -ForegroundColor Green
Write-Host "      $sums" -ForegroundColor Green
Write-Host "      sha256($zipFile) = $zipHash" -ForegroundColor DarkGray
Write-Host '解压后双击 TermDeck.exe 即可，无需安装。' -ForegroundColor Gray

# 10) 发布：两个资产必须一起上传，否则下载方无从校验。
$tag = "v$version"
$prerelease = $version -match '-'
$ghArgs = @('release', 'create', $tag, $zip, $sums, '--title', "TermDeck $version", '--generate-notes')
if ($prerelease) { $ghArgs += '--prerelease' }
# 展示用命令与实际调用分开拼：数组元素里不能自带引号，否则 & gh @ghArgs 会把引号当字符传进去。
$ghCommand = 'gh release create {0} "{1}" "{2}" --title "TermDeck {3}" --generate-notes{4}' -f `
  $tag, (Split-Path -Leaf $zip), (Split-Path -Leaf $sums), $version, $(if ($prerelease) { ' --prerelease' } else { '' })

if ($Publish) {
  if (-not (Get-Command gh -ErrorAction SilentlyContinue)) {
    throw "未找到 gh（GitHub CLI）。先安装并 gh auth login，或去掉 -Publish 走手动上传：`n$ghCommand"
  }
  Write-Host "==> 发布 $tag" -ForegroundColor Cyan
  & gh @ghArgs
  if ($LASTEXITCODE -ne 0) { throw "gh release create 失败（exit $LASTEXITCODE）。" }
  Write-Host "完成：https://github.com/bloodarea/TermDeck/releases/tag/$tag" -ForegroundColor Green
} else {
  Write-Host '==> 未加 -Publish，手动上传这两个资产（缺一不可）：' -ForegroundColor Yellow
  Write-Host "    $zipFile" -ForegroundColor Gray
  Write-Host '    SHA256SUMS' -ForegroundColor Gray
  Write-Host '    命令：' -ForegroundColor Gray
  Write-Host "    $ghCommand" -ForegroundColor Gray
}
