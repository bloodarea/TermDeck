# TermDeck 自动更新端到端演练（Windows PowerShell）
# 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
# 雷点：
#   1. 这是「真机演练」：真的打包、真的起两个进程（启动器+引擎）、真的换文件与回滚。
#      任何一步只断言观察到的事实，不为了让流程通过去放宽 engine/launcher 的校验。
#   2. 版本号三处（scripts / web\package.json / api.Version）必须同改同还原。改动用「等长字节替换」，
#      不经过编码转换：源文件里 server.go 是 LF 无 BOM、package.json 是 CRLF 无 BOM、本目录脚本带 BOM，
#      用 Set-Content 会顺手改掉编码/行尾，git diff 就变成整文件重写。
#   3. 还原靠 finally：中途失败也必须把三处版本号换回基线，否则仓库留在 alpha.4/alpha.5 上。
#   4. 只动 tmp\e2e\ 下的东西；不碰仓库根 data\、默认端口 49467、不做任何 git 写操作。
#   5. 端口 49670（假发布源）与 49561（演练实例）是固定的：收尾必须确认端口真的释放，
#      否则下一次演练会起在别人的端口上。
#   6. 本文件必须是 UTF-8 **带 BOM**。Windows PowerShell 5.1 对无 BOM 文件按系统 ANSI 解码，
#      中文注释会被解成乱码，多字节序列还可能拼出引号/花括号，直接解析失败。改完记得确认 BOM 还在。
param(
  # All = Setup + Upgrade + Rollback + Cleanup；单跑某阶段便于失败后从断点继续。
  [ValidateSet('All', 'Setup', 'Upgrade', 'Rollback', 'Cleanup', 'Status')]
  [string]$Stage = 'All'
)
$ErrorActionPreference = 'Stop'

# ---------------------------------------------------------------- 常量与路径

$script:Root = Split-Path -Parent $PSScriptRoot
$script:E2E = Join-Path $script:Root 'tmp\e2e'
$script:AppRoot = Join-Path $script:E2E 'app'
$script:DataDir = Join-Path $script:AppRoot 'data'
$script:FeedDir = Join-Path $script:E2E 'feed'
$script:EvidenceDir = Join-Path $script:E2E 'evidence'
$script:StatePath = Join-Path $script:E2E 'state.json'
$script:TimelineJsonl = Join-Path $script:EvidenceDir 'timeline.jsonl'
$script:TimelineMd = Join-Path $script:EvidenceDir 'timeline.md'
$script:AppLog = Join-Path $script:E2E 'app.log'
$script:AppErrLog = Join-Path $script:E2E 'app.err.log'
$script:FeedLog = Join-Path $script:E2E 'feed.out'
$script:FeedErrLog = Join-Path $script:E2E 'feed.err.log'
$script:BuildLog = Join-Path $script:E2E 'package.log'

$script:FeedPort = 49670
$script:AppPort = 49561
$script:DefaultPort = 49467   # 引擎默认端口：演练绝不能占用它
$script:BaseUrl = "http://127.0.0.1:$($script:AppPort)"
$script:FeedUrl = "http://127.0.0.1:$($script:FeedPort)/releases"

$script:BaseVersion = '0.1.0-alpha.3'   # 仓库基线（= 已安装版本）
$script:TargetVersion = '0.1.0-alpha.4' # 正常升级目标
$script:BadVersion = '0.1.0-alpha.5'    # 坏包版本（引擎本体被打坏，用于测启动失败回滚）

# 版本号所在的三个文件（相对仓库根）；顺序即报告顺序。
$script:VersionFiles = @(
  'scripts\package-alpha.ps1',
  'web\package.json',
  'internal\api\server.go'
)

# 引擎标记文件：升级只换 core/app，data 必须原样不动。
$script:MarkerName = 'e2e-marker.txt'
$script:MarkerValue = 'keep-me'

$script:Utf8 = New-Object System.Text.UTF8Encoding($false)

# ---------------------------------------------------------------- 输出与证据

function Step([string]$Message) {
  Write-Host ''
  Write-Host "=== $Message ===" -ForegroundColor Cyan
}
function Info([string]$Message) { Write-Host "    $Message" -ForegroundColor Gray }
function Ok([string]$Message) { Write-Host "  [OK] $Message" -ForegroundColor Green }
function Warn([string]$Message) { Write-Host "  [警告] $Message" -ForegroundColor Yellow }
function Fail([string]$Message) {
  Write-Host "  [失败] $Message" -ForegroundColor Red
  throw $Message
}
function Assert([bool]$Condition, [string]$Message) {
  if (-not $Condition) { Fail $Message }
  Ok $Message
}

# Add-Timeline 把「阶段 → 命令 → 观察 → 证据路径」追加进两份时间线文件。
function Add-Timeline([string]$StepName, [string]$Command, [string]$Observation, [string]$Evidence) {
  if (-not (Test-Path $script:EvidenceDir)) { New-Item -ItemType Directory -Path $script:EvidenceDir -Force | Out-Null }
  $now = Get-Date
  $row = [ordered]@{
    at          = $now.ToString('yyyy-MM-dd HH:mm:ss')
    stage       = $StepName
    command     = $Command
    observation = $Observation
    evidence    = $Evidence
  }
  $json = $row | ConvertTo-Json -Compress -Depth 5
  [System.IO.File]::AppendAllText($script:TimelineJsonl, $json + "`n", $script:Utf8)
  $safe = { param($t) ($t -replace '\|', '\|') }
  $line = '| {0} | {1} | `{2}` | {3} | {4} |' -f $row.at, $row.stage, $row.command, (& $safe $row.observation), (& $safe $row.evidence)
  [System.IO.File]::AppendAllText($script:TimelineMd, $line + "`n", $script:Utf8)
}

function Init-EvidenceFiles {
  if (-not (Test-Path $script:EvidenceDir)) { New-Item -ItemType Directory -Path $script:EvidenceDir -Force | Out-Null }
  if (-not (Test-Path $script:TimelineMd)) {
    $head = "# 自动更新演练时间线`n`n| 时间 | 阶段 | 命令 | 观察 | 证据 |`n| --- | --- | --- | --- | --- |`n"
    [System.IO.File]::WriteAllText($script:TimelineMd, $head, $script:Utf8)
  }
}

# ---------------------------------------------------------------- 状态文件

function Read-State {
  if (-not (Test-Path $script:StatePath)) {
    return [ordered]@{
      baseVersion     = $script:BaseVersion
      launcherPid     = 0
      feedPid         = 0
      sessionCookie   = ''
      adminUser       = 'e2e-admin'
      adminPassword   = ''
      launchUrl       = ''
      baseCoreSha256  = ''
      baselineHashes  = @{}
    }
  }
  $raw = [System.IO.File]::ReadAllText($script:StatePath)
  $obj = $raw | ConvertFrom-Json
  $out = [ordered]@{}
  foreach ($p in $obj.PSObject.Properties) { $out[$p.Name] = $p.Value }
  # PS 5.1 不能对 PSCustomObject 用字符串索引（$obj['key'] 得到空），
  # 所以 JSON 读回来的嵌套对象要显式摊平成有序字典，后面才能用 $state['baselineHashes'][$rel]。
  $hashes = [ordered]@{}
  if ($out.Contains('baselineHashes') -and $null -ne $out['baselineHashes']) {
    foreach ($p in $out['baselineHashes'].PSObject.Properties) { $hashes[$p.Name] = [string]$p.Value }
  }
  $out['baselineHashes'] = $hashes
  return $out
}

function Save-State($State) {
  # 状态必须是字典：如果某个被调函数往管道里漏了一个值，$State 会变成数组，
  # 后面每次 $State['k'] 都会报「Cannot convert value 'k' to type System.Int32」。
  # 在这里就拦下来，报清楚是内部状态被污染。
  Assert-StateDictionary $State
  if (-not (Test-Path $script:E2E)) { New-Item -ItemType Directory -Path $script:E2E -Force | Out-Null }
  [System.IO.File]::WriteAllText($script:StatePath, ($State | ConvertTo-Json -Depth 10), $script:Utf8)
}

# Assert-StateDictionary 确认演练状态还是字典，不是被管道污染出来的数组。
function Assert-StateDictionary($Value) {
  if ($Value -is [System.Collections.IDictionary]) { return }
  $type = if ($null -eq $Value) { 'null' } else { $Value.GetType().FullName }
  Fail "内部状态被污染（实际类型 $type），应为字典；多半是某个被调函数往管道里漏了返回值"
}

# ---------------------------------------------------------------- 通用工具

function Get-Sha256([string]$Path) {
  if (-not (Test-Path -LiteralPath $Path)) { return '' }
  return (Get-FileHash -Algorithm SHA256 -LiteralPath $Path).Hash.ToLowerInvariant()
}

# Write-Bytes 落盘二进制，避免被 PowerShell 的文本编码改写。
function Write-Bytes([string]$Path, [byte[]]$Bytes) {
  $dir = Split-Path -Parent $Path
  if ($dir -and -not (Test-Path $dir)) { New-Item -ItemType Directory -Path $dir -Force | Out-Null }
  [System.IO.File]::WriteAllBytes($Path, $Bytes)
}

# Start-CmdProcess 用 cmd.exe 起一个进程，重定向由 cmd 自己写文件。
#
# 雷点：这里刻意不用 Start-Process。本机环境里 NO_PROXY / no_proxy 只差大小写的重复项会让
# Windows PowerShell 5.1 的 Start-Process 直接抛 "Item has already been added. Key in
# dictionary: 'NO_PROXY'"，而这个重复项来自宿主环境、不该由演练脚本去改。
# System.Diagnostics.Process + UseShellExecute=false 不重建环境字典，因此不受影响；
# 输出交给 cmd 的 `1>` / `2>` 重定向，也就不需要在父进程里读管道（避免缓冲区写满互相等死）。
function Start-CmdProcess {
  param(
    [string]$CommandLine,
    [string]$WorkingDirectory,
    [switch]$Wait
  )
  $psi = New-Object System.Diagnostics.ProcessStartInfo
  $psi.FileName = if ($env:ComSpec) { $env:ComSpec } else { 'cmd.exe' }
  # /d 跳过 AutoRun，/s 让 cmd 只剥掉最外层引号，内部引号原样交给被调命令。
  $psi.Arguments = '/d /s /c "' + $CommandLine + '"'
  $psi.UseShellExecute = $false
  $psi.CreateNoWindow = $true
  if ($WorkingDirectory) { $psi.WorkingDirectory = $WorkingDirectory }
  $proc = New-Object System.Diagnostics.Process
  $proc.StartInfo = $psi
  if (-not $proc.Start()) { Fail "无法启动进程：$CommandLine" }
  if ($Wait) { $proc.WaitForExit() }
  return $proc
}

# Find-BytePattern 在字节数组里找一段 ASCII 的所有出现位置。
function Find-BytePattern([byte[]]$Haystack, [byte[]]$Needle) {
  $hits = New-Object System.Collections.Generic.List[int]
  if ($Needle.Length -eq 0 -or $Haystack.Length -lt $Needle.Length) { return $hits }
  $last = $Haystack.Length - $Needle.Length
  for ($i = 0; $i -le $last; $i++) {
    if ($Haystack[$i] -ne $Needle[0]) { continue }
    $match = $true
    for ($j = 1; $j -lt $Needle.Length; $j++) {
      if ($Haystack[$i + $j] -ne $Needle[$j]) { $match = $false; break }
    }
    if ($match) { $hits.Add($i) }
  }
  return $hits
}

# Set-SourceVersion 把三处版本号从 $From 换成 $To。
# 只做等长 ASCII 字节替换：不重写编码、不改行尾、不碰注释里的中文。
function Set-SourceVersion([string]$From, [string]$To) {
  if ($From.Length -ne $To.Length) { Fail "版本号长度必须一致（$From / $To），否则字节替换会破坏文件" }
  $fromBytes = [System.Text.Encoding]::ASCII.GetBytes($From)
  $toBytes = [System.Text.Encoding]::ASCII.GetBytes($To)
  foreach ($rel in $script:VersionFiles) {
    $path = Join-Path $script:Root $rel
    $bytes = [System.IO.File]::ReadAllBytes($path)
    $hits = Find-BytePattern $bytes $fromBytes
    if ($hits.Count -ne 1) { Fail "期望 $rel 里恰好 1 处 '$From'，实际 $($hits.Count) 处" }
    $offset = $hits[0]
    for ($j = 0; $j -lt $toBytes.Length; $j++) { $bytes[$offset + $j] = $toBytes[$j] }
    Write-Bytes $path $bytes
    Info "$rel : $From -> $To"
  }
}

# Find-SourceVersionHits 统计仓库工作区里某版本号的出现（排除构建产物与演练目录）。
function Find-SourceVersionHits([string]$Version) {
  $exclude = @('bin', 'dist', 'tmp', 'node_modules', '.git', 'output', '.venv', 'data', 'references')
  $results = New-Object System.Collections.Generic.List[object]
  $stack = New-Object System.Collections.Generic.Stack[string]
  $stack.Push($script:Root)
  while ($stack.Count -gt 0) {
    $dir = $stack.Pop()
    foreach ($sub in [System.IO.Directory]::GetDirectories($dir)) {
      $leaf = Split-Path -Leaf $sub
      if ($exclude -contains $leaf) { continue }
      $stack.Push($sub)
    }
    foreach ($file in [System.IO.Directory]::GetFiles($dir)) {
      $ext = [System.IO.Path]::GetExtension($file).ToLowerInvariant()
      if (@('.go', '.ts', '.tsx', '.json', '.ps1', '.md', '.js') -notcontains $ext) { continue }
      $text = ''
      try { $text = [System.IO.File]::ReadAllText($file) } catch { continue }
      if ($text.Contains($Version)) {
        $rel = $file.Substring($script:Root.Length).TrimStart('\')
        $results.Add([pscustomobject]@{ file = $rel; version = $Version })
      }
    }
  }
  return $results
}

# Get-VersionLeftovers 收集两个演练版本号（alpha.4 / alpha.5）在源码树里的出现。
function Get-VersionLeftovers {
  $hits = @()
  foreach ($v in @($script:TargetVersion, $script:BadVersion)) {
    $hits += @(Find-SourceVersionHits $v)
  }
  return $hits
}

# Is-ExpectedVersionHit 判断某个命中是不是「本来就该有」的：
#   - `*_test.go`：单测夹具里的假发布版本号
#   - `docs\internal\`：过程文档里的方案与演练记录
#   - `tests\`：AGENTS.md 规定的临时脚本目录（不入库）
#   - 本脚本自身：TARGET/BAD 版本号就是演练的定义
# 其余位置出现演练版本号才算真残留。
function Is-ExpectedVersionHit([string]$RelPath) {
  if ($RelPath -like '*_test.go') { return $true }
  if ($RelPath -like 'docs\internal\*') { return $true }
  if ($RelPath -like 'tests\*') { return $true }
  if ($RelPath -eq 'scripts\e2e-update.ps1') { return $true }
  return $false
}

# Assert-NoVersionLeftovers 三处版本文件已由哈希逐字节对齐，这里再从「全仓扫描」补一刀：
# 除了测试夹具/过程文档/本脚本，任何源文件都不许再出现演练版本号。
function Assert-NoVersionLeftovers([string]$When) {
  $hits = @(Get-VersionLeftovers)
  $expected = @()
  $unexpected = @()
  foreach ($h in $hits) {
    if (Is-ExpectedVersionHit $h.file) { $expected += $h } else { $unexpected += $h }
  }
  foreach ($h in $expected) { Info "（允许）$($h.version) @ $($h.file)" }
  if ($unexpected.Count -gt 0) {
    foreach ($h in $unexpected) { Warn "残留 $($h.version) @ $($h.file)" }
    Fail "$When：源码树里出现非预期的 alpha.4 / alpha.5 残留"
  }
  Ok "$When：无残留（非预期 0 处；$($expected.Count) 处属于单测夹具/过程文档/本脚本）"
  Add-Timeline $When '全仓扫描 alpha.4 / alpha.5' "非预期 0 处；允许清单 $($expected.Count) 处" '（本脚本输出）'
}

# ---------------------------------------------------------------- HTTP

# 雷点：参数不能声明成 [string]。Invoke-WebRequest 对 application/octet-stream 会给出 byte[]，
# 若形参是 [string]，PowerShell 会先把字节数组转成 "123 34 ..." 这种数字串，再解析必然失败。
function Convert-JsonSafe($Text) {
  if ($null -eq $Text) { return $null }
  # Invoke-WebRequest 对 application/octet-stream（例如没有扩展名的 releases 文件）
  # 返回的是 byte[] 而不是字符串，先解码再解析，否则会静默得到 null。
  if ($Text -is [byte[]]) { $Text = [System.Text.Encoding]::UTF8.GetString($Text) }
  $str = [string]$Text
  if ([string]::IsNullOrWhiteSpace($str)) { return $null }
  try { return ($str | ConvertFrom-Json) } catch { return $null }
}

function Invoke-Api {
  param(
    [string]$Method = 'GET',
    [string]$Path,
    $Body = $null,
    $Session = $null,
    [int]$TimeoutSec = 30
  )
  $params = @{
    Uri                = $script:BaseUrl + $Path
    Method             = $Method
    UseBasicParsing    = $true
    TimeoutSec         = $TimeoutSec
    ErrorAction        = 'Stop'
  }
  if ($null -ne $Session) { $params['WebSession'] = $Session }
  if ($null -ne $Body) {
    $params['Body'] = ($Body | ConvertTo-Json -Compress -Depth 6)
    $params['ContentType'] = 'application/json'
  }
  try {
    $r = Invoke-WebRequest @params
    $text = $r.Content
    if ($text -is [byte[]]) { $text = [System.Text.Encoding]::UTF8.GetString($text) }
    return [pscustomobject]@{ Status = [int]$r.StatusCode; Text = $text; Json = (Convert-JsonSafe $text); Error = '' }
  } catch {
    $resp = $_.Exception.Response
    if ($null -ne $resp) {
      $code = 0
      try { $code = [int]$resp.StatusCode } catch { $code = 0 }
      $text = ''
      try {
        $stream = $resp.GetResponseStream()
        if ($null -ne $stream) {
          $sr = New-Object System.IO.StreamReader($stream)
          $text = $sr.ReadToEnd()
          $sr.Close()
        }
      } catch { }
      return [pscustomobject]@{ Status = $code; Text = $text; Json = (Convert-JsonSafe $text); Error = '' }
    }
    return [pscustomobject]@{ Status = 0; Text = ''; Json = $null; Error = $_.Exception.Message }
  }
}

# Test-PortListening 用真实 TCP 连接判断端口是否有人在监听（比 Get-NetTCPConnection 快且不依赖 CIM）。
function Test-PortListening([int]$Port) {
  $client = New-Object System.Net.Sockets.TcpClient
  try {
    $iar = $client.BeginConnect('127.0.0.1', $Port, $null, $null)
    if (-not $iar.AsyncWaitHandle.WaitOne(400)) { return $false }
    $client.EndConnect($iar)
    return $true
  } catch {
    return $false
  } finally {
    try { $client.Close() } catch { }
  }
}

function Wait-PortListening([int]$Port, [int]$Seconds) {
  $deadline = (Get-Date).AddSeconds($Seconds)
  while ((Get-Date) -lt $deadline) {
    if (Test-PortListening $Port) { return $true }
    Start-Sleep -Milliseconds 250
  }
  return $false
}

# Get-PortOwnerProcess 取出监听某端口的进程，并核对它的可执行文件路径属于本演练目录。
# 只结束自己拉起来的进程：路径不在 tmp\e2e 下一律拒绝。
function Get-PortOwnerProcess([int]$Port) {
  $conns = @()
  try { $conns = Get-NetTCPConnection -State Listen -LocalPort $Port -ErrorAction Stop } catch { $conns = @() }
  foreach ($c in $conns) {
    $procId = [int]$c.OwningProcess
    if ($procId -le 0) { continue }
    $p = Get-Process -Id $procId -ErrorAction SilentlyContinue
    if ($null -eq $p) { continue }
    $path = ''
    try { $path = $p.Path } catch { $path = '' }
    return [pscustomobject]@{ Port = $Port; Pid = $procId; Path = $path; Process = $p }
  }
  return $null
}

# ---------------------------------------------------------------- 打包

function Invoke-Package([string]$Label) {
  $scriptPath = Join-Path $script:Root 'scripts\package-alpha.ps1'
  Info "运行 scripts\package-alpha.ps1（$Label）…"
  if (-not (Test-Path $script:E2E)) { New-Item -ItemType Directory -Path $script:E2E -Force | Out-Null }
  # 打包放到独立 powershell 进程里跑，判成败只看退出码：
  # vite 会往 stderr 写正常进度（大 chunk 警告之类），在本进程里 `*>&1` 会让
  # $ErrorActionPreference='Stop' 把 stderr 行当成 NativeCommandError 抛出来，
  # 于是「构建成功」被误判成失败。
  $outLog = Join-Path $script:E2E 'package.out.log'
  $errLog = Join-Path $script:E2E 'package.err.log'
  $line = 'powershell.exe -NoProfile -ExecutionPolicy Bypass -File "{0}" 1>"{1}" 2>"{2}"' -f $scriptPath, $outLog, $errLog
  $proc = Start-CmdProcess -CommandLine $line -WorkingDirectory $script:Root -Wait

  $outText = ''
  $errText = ''
  if (Test-Path $outLog) { $outText = [System.IO.File]::ReadAllText($outLog) }
  if (Test-Path $errLog) { $errText = [System.IO.File]::ReadAllText($errLog) }
  $combined = "`n===== $Label @ $(Get-Date -Format 'HH:mm:ss') exit=$($proc.ExitCode) =====`n" + $outText + $errText
  [System.IO.File]::AppendAllText($script:BuildLog, $combined, $script:Utf8)

  if ($proc.ExitCode -ne 0) {
    $tail = (($outText + "`n" + $errText) -split "`r?`n" | Where-Object { $_.Trim() -ne '' } | Select-Object -Last 15) -join "`n"
    Fail "打包失败（$Label，exit $($proc.ExitCode)）：`n$tail`n（完整日志：$outLog / $errLog）"
  }
  Ok "打包完成（$Label，exit 0）"
}

function Get-DistStage([string]$Version) { Join-Path $script:Root "dist\TermDeck-$Version-Windows-x64" }
function Get-DistZip([string]$Version) { Join-Path $script:Root "dist\TermDeck-$Version-Windows-x64.zip" }

# ---------------------------------------------------------------- 发布源

# Write-Releases 生成形状与 GitHub Releases 列表一致的 releases JSON。
# $Versions 里的每个版本都会生成一条 release，资产是「该版本 zip」+ 共享的 SHA256SUMS。
function Write-Releases([string[]]$Versions) {
  $sumsPath = Join-Path $script:FeedDir 'SHA256SUMS'
  $sumsUrl = "http://127.0.0.1:$($script:FeedPort)/SHA256SUMS"
  $sumsSize = if (Test-Path $sumsPath) { (Get-Item $sumsPath).Length } else { 0 }
  $list = New-Object System.Collections.Generic.List[object]
  $index = 0
  foreach ($v in $Versions) {
    $zipName = "TermDeck-$v-Windows-x64.zip"
    $zipPath = Join-Path $script:FeedDir $zipName
    if (-not (Test-Path $zipPath)) { Fail "feed 里缺少 $zipName，无法生成 releases" }
    $index++
    $assets = @(
      [ordered]@{
        name                 = $zipName
        browser_download_url = "http://127.0.0.1:$($script:FeedPort)/$zipName"
        size                 = (Get-Item $zipPath).Length
      },
      [ordered]@{
        name                 = 'SHA256SUMS'
        browser_download_url = $sumsUrl
        size                 = $sumsSize
      }
    )
    # 最新版本排在前面，和 GitHub 列表（按发布时间倒序）一致。
    $list.Insert(0, [ordered]@{
        tag_name     = "v$v"
        name         = "TermDeck $v"
        html_url     = "http://127.0.0.1:$($script:FeedPort)/releases/note-$v"
        published_at = (Get-Date).ToUniversalTime().AddMinutes(-1 * $index).ToString('yyyy-MM-ddTHH:mm:ssZ')
        prerelease   = ($v -match '-')
        draft        = $false
        assets       = $assets
      })
  }
  # 必须落成 JSON 数组：引擎用 json.NewDecoder 直接解 []releaseInfo。
  # PS 5.1 的 ConvertTo-Json 会把单元素数组降级成对象（没有 -AsArray），
  # 所以逐条序列化后手工拼数组，保证「一条 release」时也是 [...]。
  $items = @($list | ForEach-Object { $_ | ConvertTo-Json -Depth 8 -Compress })
  $json = '[' + "`n  " + ($items -join ",`n  ") + "`n]" + "`n"
  [System.IO.File]::WriteAllText((Join-Path $script:FeedDir 'releases'), $json, $script:Utf8)
  Ok "生成 releases（$($Versions -join ', ')）：$(Join-Path $script:FeedDir 'releases')"
}

# Write-FeedChecksums 重新计算 feed 里所有 zip 的 SHA256SUMS（两行，保持 GNU coreutils 格式）。
function Write-FeedChecksums {
  $lines = New-Object System.Collections.Generic.List[string]
  foreach ($zip in Get-ChildItem -Path $script:FeedDir -Filter 'TermDeck-*-Windows-x64.zip' | Sort-Object Name) {
    $hash = (Get-FileHash -Algorithm SHA256 -LiteralPath $zip.FullName).Hash.ToLowerInvariant()
    $lines.Add("$hash  $($zip.Name)")
  }
  $text = ($lines -join "`n") + "`n"
  [System.IO.File]::WriteAllText((Join-Path $script:FeedDir 'SHA256SUMS'), $text, $script:Utf8)
  Ok "重算 SHA256SUMS：$($lines.Count) 条"
  foreach ($l in $lines) { Info $l }
}

function Start-FeedServer($State) {
  Assert-StateDictionary $State
  if (Test-PortListening $script:FeedPort) {
    $owner = Get-PortOwnerProcess $script:FeedPort
    Info "端口 $($script:FeedPort) 已在监听（PID $($owner.Pid)），复用"
    if ($State -and $owner) { $State['feedPid'] = $owner.Pid }
    return $State
  }
  Info "启动静态发布源：python -m http.server $($script:FeedPort) --bind 127.0.0.1 --directory tmp\e2e\feed"
  $line = 'python -m http.server {0} --bind 127.0.0.1 --directory "{1}" 1>"{2}" 2>"{3}"' -f `
    $script:FeedPort, $script:FeedDir, $script:FeedLog, $script:FeedErrLog
  $p = Start-CmdProcess -CommandLine $line -WorkingDirectory $script:Root
  if (-not (Wait-PortListening $script:FeedPort 15)) { Fail "静态发布源未能在 $($script:FeedPort) 上监听（见 $script:FeedErrLog）" }
  if ($State) { $State['feedPid'] = $p.Id }
  Ok "静态发布源已就绪：http://127.0.0.1:$($script:FeedPort)/（PID $($p.Id)）"
  return $State
}

function Stop-FeedServer($State) {
  $stopped = New-Object System.Collections.Generic.List[int]
  $owner = Get-PortOwnerProcess $script:FeedPort
  if ($owner) {
    if ($owner.Path -and $owner.Path -notlike "*\tmp\e2e\*" -and (Split-Path -Leaf $owner.Path) -notlike 'python*') {
      Warn "端口 $($script:FeedPort) 的进程 $($owner.Path) 不是本演练拉起的，跳过"
    } else {
      Stop-Process -Id $owner.Pid -Force -ErrorAction SilentlyContinue
      $stopped.Add($owner.Pid)
    }
  }
  if ($State -and [int]$State['feedPid'] -gt 0 -and -not ($stopped -contains [int]$State['feedPid'])) {
    $p = Get-Process -Id ([int]$State['feedPid']) -ErrorAction SilentlyContinue
    if ($p -and ((Split-Path -Leaf $p.ProcessName) -like 'python*')) {
      Stop-Process -Id ([int]$State['feedPid']) -Force -ErrorAction SilentlyContinue
      $stopped.Add([int]$State['feedPid'])
    }
  }
  Start-Sleep -Milliseconds 500
  Assert (-not (Test-PortListening $script:FeedPort)) "端口 $($script:FeedPort) 已释放"
  return $stopped
}

# ---------------------------------------------------------------- 应用进程

# Start-App 拉起 tmp\e2e\app\TermDeck.exe（启动器），由它带起 core\termdeck-core.exe。
function Start-App($State, [string]$Reason) {
  Assert-StateDictionary $State
  if (Test-PortListening $script:AppPort) {
    $owner = Get-PortOwnerProcess $script:AppPort
    Fail "端口 $($script:AppPort) 已被占用（PID $($owner.Pid)），不覆盖别人的进程"
  }
  $exe = Join-Path $script:AppRoot 'TermDeck.exe'
  if (-not (Test-Path $exe)) { Fail "找不到 $exe（先跑 Setup）" }
  if (-not $State['adminPassword']) { Fail 'state 里没有 adminPassword（先跑 Setup）' }

  # 环境变量只给这一个实例：数据目录、本地文件根、端口都在演练目录内。
  $env:TERMDECK_DATA_DIR = $script:DataDir
  $env:TERMDECK_LOCAL_ROOT = Join-Path $script:DataDir 'local'
  $env:TERMDECK_LISTEN = "127.0.0.1:$($script:AppPort)"
  $env:TERMDECK_NO_BROWSER = '1'
  $env:TERMDECK_NO_PAUSE = '1'
  $env:TERMDECK_UPDATE_FEED = $script:FeedUrl
  # 首次启动要建管理员：给固定口令，避免 data\initial-admin.txt 里出现随机口令。
  $env:TERMDECK_ADMIN_USER = [string]$State['adminUser']
  $env:TERMDECK_ADMIN_PASSWORD = [string]$State['adminPassword']

  Info "启动 $exe（$Reason）"
  $line = '"{0}" 1>"{1}" 2>"{2}"' -f $exe, $script:AppLog, $script:AppErrLog
  $null = Start-CmdProcess -CommandLine $line -WorkingDirectory $script:AppRoot
  if (-not (Wait-PortListening $script:AppPort 40)) {
    Fail "实例未能在 $($script:AppPort) 上监听（$Reason），见 $script:AppLog / $script:AppErrLog"
  }

  # cmd 只是外壳，真正的启动器是 TermDeck.exe：按路径认领，收尾时只杀自己这几个。
  $launcher = Get-Process -Name 'TermDeck' -ErrorAction SilentlyContinue |
    Where-Object { $_.Path -and $_.Path.StartsWith($script:AppRoot, [System.StringComparison]::OrdinalIgnoreCase) } |
    Select-Object -First 1
  if ($launcher) { $State['launcherPid'] = $launcher.Id }
  $owner = Get-PortOwnerProcess $script:AppPort
  if ($owner) { $State['enginePid'] = $owner.Pid }
  Ok "实例已监听 127.0.0.1:$($script:AppPort)（启动器 PID $($State['launcherPid'])，引擎 PID $($State['enginePid'])）"
  return $State
}

# Get-LaunchUrl 从日志里取最后一条带令牌的启动地址（引擎重启会再打印一次）。
# 雷点：日志文件被 cmd 的 `>` 重定向一直持有着，File.ReadAllText 会报「正由另一进程使用」；
# 必须用 FileShare.ReadWrite 打开才能边写边读。
function Read-TextShared([string]$Path) {
  if (-not (Test-Path -LiteralPath $Path)) { return '' }
  for ($i = 0; $i -lt 10; $i++) {
    try {
      $fs = [System.IO.File]::Open($Path, [System.IO.FileMode]::Open, [System.IO.FileAccess]::Read, [System.IO.FileShare]::ReadWrite)
      try {
        $sr = New-Object System.IO.StreamReader($fs, [System.Text.Encoding]::UTF8)
        $text = $sr.ReadToEnd()
        $sr.Close()
        return $text
      } finally {
        $fs.Close()
      }
    } catch {
      Start-Sleep -Milliseconds 200
    }
  }
  return ''
}

function Get-LaunchUrl {
  $pattern = 'http://127\.0\.0\.1:\d+/\?t=[A-Za-z0-9_\-]+'
  $candidates = @()
  foreach ($f in @($script:AppLog, $script:AppErrLog)) {
    $text = Read-TextShared $f
    if (-not $text) { continue }
    $m = [regex]::Matches($text, $pattern)
    foreach ($x in $m) { $candidates += $x.Value }
  }
  if ($candidates.Count -eq 0) { return '' }
  return $candidates[$candidates.Count - 1]
}

# Connect-App 换出会话：优先用 ?t= 启动地址（令牌门禁开时直接签发会话 Cookie），
# 门禁没开时该地址不给会话，退回用管理员口令登录。
function Connect-App($State) {
  $url = Get-LaunchUrl
  if (-not $url) { Fail "日志里没有找到带 ?t= 的启动地址（$script:AppLog）" }
  $State['launchUrl'] = $url
  Info "启动地址：$url"

  $session = New-Object Microsoft.PowerShell.Commands.WebRequestSession
  try {
    $null = Invoke-WebRequest -Uri $url -UseBasicParsing -WebSession $session -MaximumRedirection 5 -TimeoutSec 20
    Info "已用启动地址换取会话 Cookie（$($session.Cookies.Count) 个）"
  } catch {
    Info "访问启动地址返回异常（$($_.Exception.Message)），继续尝试登录"
  }

  $probe = Invoke-Api -Path '/api/auth/me' -Session $session
  if ($probe.Status -eq 200) {
    Ok '启动令牌会话可用（/api/auth/me = 200）'
  } else {
    Info "/api/auth/me = $($probe.Status)，改用管理员口令登录"
    $login = Invoke-Api -Method POST -Path '/api/auth/login' -Session $session -Body @{
      username = [string]$State['adminUser']
      password = [string]$State['adminPassword']
    }
    if ($login.Status -ne 200) { Fail "登录失败：HTTP $($login.Status) $($login.Text)" }
    Ok '管理员登录成功'
  }
  return $session
}

function Get-ReportedVersion($Session) {
  $r = Invoke-Api -Path '/api/version' -Session $Session -TimeoutSec 5
  if ($r.Status -eq 200 -and $r.Json) { return [string]$r.Json.version }
  return ''
}

# Stop-App 结束本演练的实例：先按端口找监听进程（引擎），必要时再收启动器。
function Stop-App($State) {
  $stopped = New-Object System.Collections.Generic.List[int]
  $enginePid = [int]$State['enginePid']
  if ($enginePid -le 0) {
    $owner = Get-PortOwnerProcess $script:AppPort
    if ($owner) { $enginePid = $owner.Pid }
  }
  if ($enginePid -gt 0) {
    $p = Get-Process -Id $enginePid -ErrorAction SilentlyContinue
    if ($p) {
      $okToKill = $false
      try { if ($p.Path -and $p.Path.StartsWith($script:AppRoot, [System.StringComparison]::OrdinalIgnoreCase)) { $okToKill = $true } } catch { }
      if ($okToKill) {
        Stop-Process -Id $enginePid -Force -ErrorAction SilentlyContinue
        $stopped.Add($enginePid)
      } else {
        Warn "端口 $($script:AppPort) 的进程 $enginePid 不在 $script:AppRoot 下，跳过"
      }
    }
  }
  $launcherPid = [int]$State['launcherPid']
  if ($launcherPid -gt 0 -and -not ($stopped -contains $launcherPid)) {
    $p = Get-Process -Id $launcherPid -ErrorAction SilentlyContinue
    if ($p) {
      $okToKill = $false
      try { if ($p.Path -and $p.Path.StartsWith($script:AppRoot, [System.StringComparison]::OrdinalIgnoreCase)) { $okToKill = $true } } catch { }
      if ($okToKill) {
        Stop-Process -Id $launcherPid -Force -ErrorAction SilentlyContinue
        $stopped.Add($launcherPid)
      }
    }
  }
  # 启动器收掉后引擎应随之退出；给它几秒再复查端口。
  $deadline = (Get-Date).AddSeconds(15)
  while ((Get-Date) -lt $deadline -and (Test-PortListening $script:AppPort)) { Start-Sleep -Milliseconds 300 }
  if (Test-PortListening $script:AppPort) {
    $owner = Get-PortOwnerProcess $script:AppPort
    if ($owner) {
      try {
        if ($owner.Path -and $owner.Path.StartsWith($script:AppRoot, [System.StringComparison]::OrdinalIgnoreCase)) {
          Stop-Process -Id $owner.Pid -Force -ErrorAction SilentlyContinue
          $stopped.Add($owner.Pid)
        }
      } catch { }
    }
    Start-Sleep -Milliseconds 800
  }
  Assert (-not (Test-PortListening $script:AppPort)) "端口 $($script:AppPort) 已释放"
  return $stopped
}

# Poll-VersionUntil 每秒采一次 /api/version，返回时间线（秒, 观察值）。
# 停条件拿到的是上下文对象而不是裸字符串：回滚演练必须先看到「引擎下线」再看到旧版本回来，
# 否则第 1 秒就会命中「还是 alpha.4」而误判成回滚已经完成。
function Poll-VersionUntil($Session, [int]$Seconds, [scriptblock]$StopWhen, [string]$Label) {
  $timeline = New-Object System.Collections.Generic.List[object]
  $sawDown = $false
  for ($i = 1; $i -le $Seconds; $i++) {
    $r = Invoke-Api -Path '/api/version' -Session $Session -TimeoutSec 3
    $observed = if ($r.Status -eq 200 -and $r.Json) { "version=$([string]$r.Json.version)" } elseif ($r.Status -gt 0) { "HTTP $($r.Status)" } else { 'engine-down' }
    if ($observed -eq 'engine-down' -or $observed -like 'HTTP *') { $sawDown = $true }
    $timeline.Add([pscustomobject]@{ second = $i; observed = $observed; engineDown = $sawDown })
    Info ("[{0}] {1,2}s  {2}" -f $Label, $i, $observed)
    $ctx = [pscustomobject]@{
      second   = $i
      observed = $observed
      sawDown  = $sawDown
      timeline = $timeline
    }
    if (& $StopWhen $ctx) { break }
    Start-Sleep -Seconds 1
  }
  return $timeline
}

# ---------------------------------------------------------------- 阶段 0

function Invoke-Preflight {
  Step '阶段 0 前置确认'
  $checks = @(
    @{ Name = 'go build ./...'; Args = @('build', './...') },
    @{ Name = 'go test ./cmd/launcher/'; Args = @('test', './cmd/launcher/') },
    @{ Name = 'go test ./internal/api/ -run TestUpdate'; Args = @('test', './internal/api/', '-run', 'TestUpdate') }
  )
  foreach ($c in $checks) {
    Info ("运行 {0}" -f $c.Name)
    $goArgs = [string[]]$c.Args
    Push-Location $script:Root
    try {
      $out = & go @goArgs 2>&1
      $code = $LASTEXITCODE
    } finally {
      Pop-Location
    }
    if ($code -ne 0) {
      $tail = ($out | Select-Object -Last 25) -join "`n"
      Fail ("{0} 失败（exit {1}）：`n{2}" -f $c.Name, $code, $tail)
    }
    Ok ("{0} → exit 0" -f $c.Name)
    Add-Timeline '阶段0' $c.Name 'exit 0' '（控制台）'
  }
}

# ---------------------------------------------------------------- 阶段 1

function Invoke-SetupBaseInstall($State) {
  Step '阶段 1 搭建「已安装的 alpha.3」'

  if (Test-Path $script:AppRoot) {
    Info "清理旧的安装根 $($script:AppRoot)"
    Remove-Item -Recurse -Force $script:AppRoot
  }
  if (Test-Path $script:FeedDir) {
    Info "清理旧的发布源 $($script:FeedDir)"
    Remove-Item -Recurse -Force $script:FeedDir
  }

  Assert-SourceVersionEquals $script:BaseVersion
  Invoke-Package "alpha.3 基线打包"
  $stageDir = Get-DistStage $script:BaseVersion
  Assert (Test-Path $stageDir) "打包目录存在：$stageDir"
  Assert (Test-Path (Get-DistZip $script:BaseVersion)) "打包 zip 存在：$(Get-DistZip $script:BaseVersion)"

  New-Item -ItemType Directory -Path $script:E2E -Force | Out-Null
  Copy-Item -Recurse -Force $stageDir $script:AppRoot
  Ok "整目录复制到 $script:AppRoot（安装根）"

  New-Item -ItemType Directory -Path (Join-Path $script:DataDir 'local') -Force | Out-Null
  Write-Bytes (Join-Path $script:DataDir $script:MarkerName) ([System.Text.Encoding]::UTF8.GetBytes($script:MarkerValue))
  Assert ((Get-Content -LiteralPath (Join-Path $script:DataDir $script:MarkerName) -Raw) -eq $script:MarkerValue) "写入 data\$($script:MarkerName) = $($script:MarkerValue)"

  $coreSha = Get-Sha256 (Join-Path $script:AppRoot 'core\termdeck-core.exe')
  Assert ($coreSha.Length -eq 64) "记录 alpha.3 引擎哈希：$coreSha"
  $State['baseCoreSha256'] = $coreSha

  # 记录三处版本文件的基线哈希：后面每次改回都要和它逐字节对齐。
  $hashes = [ordered]@{}
  foreach ($rel in $script:VersionFiles) { $hashes[$rel] = Get-Sha256 (Join-Path $script:Root $rel) }
  $State['baselineHashes'] = $hashes
  Save-State $State

  Add-Timeline '阶段1' 'scripts\package-alpha.ps1 + 复制到 tmp\e2e\app' "core sha256=$coreSha" $script:AppRoot
  Add-Timeline '阶段1' "写入 data\$($script:MarkerName)" $script:MarkerValue (Join-Path $script:DataDir $script:MarkerName)
  return $State
}

# Assert-SourceVersionEquals 只做读校验：三处都含 $Want、且不含另一个已知版本号。
# 雷点：这里绝不能有返回值。函数体里的 `return $true` 会被写进调用者的输出管道，
# 于是 `$State = Invoke-Xxx $State` 会拿到 [true, $State] 这样的数组，后面 $State['k'] 直接炸成
# "Cannot convert value ... to type System.Int32"。
function Assert-SourceVersionEquals([string]$Want) {
  $others = @($script:BaseVersion, $script:TargetVersion, $script:BadVersion) | Where-Object { $_ -ne $Want }
  foreach ($rel in $script:VersionFiles) {
    $path = Join-Path $script:Root $rel
    $text = [System.IO.File]::ReadAllText($path)
    if (-not $text.Contains($Want)) { Fail "$rel 里没有 '$Want'" }
    foreach ($o in $others) {
      if ($text.Contains($o)) { Fail "$rel 里残留了 '$o'" }
    }
  }
}

# ---------------------------------------------------------------- 阶段 2

function Invoke-BuildTargetRelease($State) {
  Step "阶段 2 造 $($script:TargetVersion) 发布包"

  New-Item -ItemType Directory -Path $script:FeedDir -Force | Out-Null

  $before = @{}
  foreach ($rel in $script:VersionFiles) { $before[$rel] = Get-Sha256 (Join-Path $script:Root $rel) }

  Set-SourceVersion $script:BaseVersion $script:TargetVersion
  try {
    Assert-SourceVersionEquals $script:TargetVersion
    Invoke-Package "$($script:TargetVersion) 打包"
    $zip = Get-DistZip $script:TargetVersion
    Assert (Test-Path $zip) "得到 $zip"
    $sums = Join-Path $script:Root 'dist\SHA256SUMS'
    Assert (Test-Path $sums) "得到 $sums"
    $sumsText = [System.IO.File]::ReadAllText($sums)
    Assert ($sumsText.Contains("TermDeck-$($script:TargetVersion)-Windows-x64.zip")) "SHA256SUMS 里记录了 $($script:TargetVersion) 的 zip"

    Copy-Item -Force $zip (Join-Path $script:FeedDir (Split-Path -Leaf $zip))
    Copy-Item -Force $sums (Join-Path $script:FeedDir 'SHA256SUMS')
    Ok "已放入发布源：$(Split-Path -Leaf $zip) + SHA256SUMS"
    $zipSha = Get-Sha256 (Join-Path $script:FeedDir (Split-Path -Leaf $zip))
    Info "sha256($(Split-Path -Leaf $zip)) = $zipSha"

    Add-Timeline '阶段2' "改版本号 + scripts\package-alpha.ps1" "$($script:TargetVersion) 打包成功" $zip
    Add-Timeline '阶段2' '复制 zip + SHA256SUMS 到 tmp\e2e\feed' $zipSha (Join-Path $script:FeedDir (Split-Path -Leaf $zip))
  } finally {
    # 无论上面成功与否，源码都必须回到基线。
    Set-SourceVersion $script:TargetVersion $script:BaseVersion
    Assert-SourceVersionEquals $script:BaseVersion
    foreach ($rel in $script:VersionFiles) {
      $now = Get-Sha256 (Join-Path $script:Root $rel)
      if ($now -ne $before[$rel]) { Fail "$rel 改回后与基线不一致（$now != $($before[$rel])）" }
    }
    Ok '三处版本号已改回 alpha.3，且文件哈希与改前逐字节一致'
  }

  Step '阶段 2b 用基线源码重新打包，确认仓库处于可发布状态'
  Invoke-Package '基线复核打包（alpha.3）'
  Assert (Test-Path (Get-DistZip $script:BaseVersion)) "基线 zip 重新生成：$(Get-DistZip $script:BaseVersion)"

  Step '阶段 2c 扫描残留版本号'
  Assert-NoVersionLeftovers '阶段2c'
  return $State
}

# ---------------------------------------------------------------- 阶段 3

function Invoke-FeedSetup($State) {
  Step '阶段 3 本地假发布源'
  New-Item -ItemType Directory -Path $script:FeedDir -Force | Out-Null
  Write-FeedChecksums
  Write-Releases @($script:TargetVersion)
  $State = Start-FeedServer $State
  Save-State $State

  $r = $null
  try { $r = Invoke-WebRequest -Uri $script:FeedUrl -UseBasicParsing -TimeoutSec 10 } catch { Fail "取不到 $($script:FeedUrl)：$($_.Exception.Message)" }
  # @() 包一层：ConvertFrom-Json 对单元素数组会解包成对象，直接下标会拿到空值。
  $json = @(Convert-JsonSafe $r.Content)
  Assert ($null -ne $json[0]) "releases 可被解析（$($json.Count) 条）"
  Assert ([string]$json[0].tag_name -eq "v$($script:TargetVersion)") "最新 tag_name = v$($script:TargetVersion)"

  Add-Timeline '阶段3' "python -m http.server $($script:FeedPort) --bind 127.0.0.1 --directory tmp\e2e\feed" "GET /releases = 200，$($json.Count) 条" $script:FeedLog
  return $State
}

# ---------------------------------------------------------------- 阶段 4

function Invoke-StartInstance($State) {
  Step "阶段 4 启动 alpha.3 实例（端口 $($script:AppPort)）"
  $State = Start-App $State 'alpha.3'
  Save-State $State

  $session = Connect-App $State
  Save-State $State

  $r = Invoke-Api -Path '/api/version' -Session $session
  Assert ($r.Status -eq 200) "GET /api/version = 200"
  Assert ([string]$r.Json.version -eq $script:BaseVersion) "version = $($r.Json.version)（期望 $($script:BaseVersion)）"
  Info "dataVersion=$($r.Json.dataVersion) launcherVersion=$($r.Json.launcherVersion)"
  Add-Timeline '阶段4' '启动 TermDeck.exe + GET /api/version' "version=$($r.Json.version)" $script:AppLog
  $State['enginePid'] = 0
  $owner = Get-PortOwnerProcess $script:AppPort
  if ($owner) { $State['enginePid'] = $owner.Pid }
  Save-State $State
  return $State
}

# ---------------------------------------------------------------- 阶段 5

function Invoke-Upgrade($State) {
  Step "阶段 5 升级链路：$($script:BaseVersion) -> $($script:TargetVersion)"

  $session = Connect-App $State

  $version = Invoke-Api -Path '/api/version' -Session $session
  Assert ($version.Status -eq 200 -and [string]$version.Json.version -eq $script:BaseVersion) "起点版本 = $($version.Json.version)"

  $check = Invoke-Api -Path '/api/update/check' -Session $session
  Assert ($check.Status -eq 200) "GET /api/update/check = 200"
  Assert ([string]$check.Json.latestVersion -eq $script:TargetVersion) "latestVersion = $($check.Json.latestVersion)"
  Assert ($check.Json.updateAvailable -eq $true) "updateAvailable = $($check.Json.updateAvailable)"
  Add-Timeline '阶段5' 'GET /api/update/check' "latestVersion=$($check.Json.latestVersion) updateAvailable=$($check.Json.updateAvailable)" '（见 evidence\timeline.jsonl）'

  $zipPath = Join-Path $script:FeedDir "TermDeck-$($script:TargetVersion)-Windows-x64.zip"
  $feedSha = (Get-FileHash -Algorithm SHA256 -LiteralPath $zipPath).Hash.ToLowerInvariant()

  $prepare = Invoke-Api -Method POST -Path '/api/update/prepare' -Session $session
  Assert ($prepare.Status -eq 200) "POST /api/update/prepare = 200"
  Assert ([string]$prepare.Json.version -eq $script:TargetVersion) "prepare.version = $($prepare.Json.version)"
  Assert ([string]$prepare.Json.packageSha256 -eq $feedSha) "packageSha256 与 feed zip 实际哈希一致（$feedSha）"
  Info "packageBytes=$($prepare.Json.packageBytes) preparedAt=$($prepare.Json.preparedAt)"
  Add-Timeline '阶段5' 'POST /api/update/prepare' "200 version=$($prepare.Json.version) sha256=$($prepare.Json.packageSha256)" '（见 evidence\timeline.jsonl）'

  $status = Invoke-Api -Path '/api/update/status' -Session $session
  Assert ($status.Status -eq 200 -and [string]$status.Json.state -eq 'ready') "GET /api/update/status state = $($status.Json.state)"
  Assert (Test-Path (Join-Path $script:DataDir 'updates\pending.json')) 'data\updates\pending.json 已写出'

  $apply = Invoke-Api -Method POST -Path '/api/update/apply' -Session $session
  Assert ($apply.Status -eq 202) "POST /api/update/apply = 202"
  Add-Timeline '阶段5' 'POST /api/update/apply' "202 accepted=$($apply.Json.accepted) restarting=$($apply.Json.restarting)" '（见 evidence\timeline.jsonl）'

  Info '每秒轮询 /api/version，最多 40 秒'
  $timeline = Poll-VersionUntil $session 40 { param($c) $c.observed -eq "version=$($script:TargetVersion)" } '升级'
  $saw = $timeline | Where-Object { $_.observed -eq "version=$($script:TargetVersion)" } | Select-Object -First 1
  Assert ($null -ne $saw) "在 $($saw.second) 秒后观测到 version=$($script:TargetVersion)"
  [System.IO.File]::WriteAllText((Join-Path $script:EvidenceDir 'upgrade-timeline.json'), ($timeline | ConvertTo-Json -Depth 4), $script:Utf8)
  Add-Timeline '阶段5' '轮询 GET /api/version' "第 $($saw.second) 秒出现 $($script:TargetVersion)（共采样 $($timeline.Count) 次）" (Join-Path $script:EvidenceDir 'upgrade-timeline.json')

  # 断言：组件真的换了、状态文件对、用户数据没动。
  $newCoreSha = Get-Sha256 (Join-Path $script:AppRoot 'core\termdeck-core.exe')
  Assert ($newCoreSha -ne [string]$State['baseCoreSha256']) "core\termdeck-core.exe 哈希已变化（$newCoreSha）"
  Add-Timeline '阶段5' '比较 core 哈希' "$($State['baseCoreSha256']) -> $newCoreSha" (Join-Path $script:AppRoot 'core\termdeck-core.exe')

  Assert (Test-Path (Join-Path $script:DataDir 'updates\applied.json')) 'data\updates\applied.json 存在'
  $applied = [System.IO.File]::ReadAllText((Join-Path $script:DataDir 'updates\applied.json'))
  Info "applied.json = $applied"
  Copy-Item -Force (Join-Path $script:DataDir 'updates\applied.json') (Join-Path $script:EvidenceDir 'applied.json') -ErrorAction SilentlyContinue
  Add-Timeline '阶段5' '读取 data\updates\applied.json' ($applied -replace "`r?`n", ' ') (Join-Path $script:EvidenceDir 'applied.json')

  $marker = Get-Content -LiteralPath (Join-Path $script:DataDir $script:MarkerName) -Raw
  Assert ($marker -eq $script:MarkerValue) "data\$($script:MarkerName) 仍为 $($script:MarkerValue)（用户数据未被覆盖）"

  Assert (-not (Test-Path (Join-Path $script:DataDir 'updates\pending.json'))) 'data\updates\pending.json 已被删除'

  # .prev 的清理发生在版本校验通过之后，留一点余量再断言。
  $deadline = (Get-Date).AddSeconds(10)
  while ((Get-Date) -lt $deadline) {
    if (-not (Test-Path (Join-Path $script:AppRoot 'core.prev')) -and -not (Test-Path (Join-Path $script:AppRoot 'app.prev'))) { break }
    Start-Sleep -Milliseconds 300
  }
  Assert (-not (Test-Path (Join-Path $script:AppRoot 'core.prev'))) 'core.prev 已被清理'
  Assert (-not (Test-Path (Join-Path $script:AppRoot 'app.prev'))) 'app.prev 已被清理'
  Add-Timeline '阶段5' '检查安装根' 'core.prev/app.prev 已清理、pending.json 已删除、data 未变' $script:AppRoot

  $owner = Get-PortOwnerProcess $script:AppPort
  if ($owner) { $State['enginePid'] = $owner.Pid }
  Save-State $State
  Ok '升级链路通过'
  return $State
}

# ---------------------------------------------------------------- 阶段 6

function Invoke-RollbackDrill($State) {
  Step "阶段 6 回滚链路：$($script:TargetVersion) <- 坏包 $($script:BadVersion)"

  $before = @{}
  foreach ($rel in $script:VersionFiles) { $before[$rel] = Get-Sha256 (Join-Path $script:Root $rel) }

  Set-SourceVersion $script:BaseVersion $script:BadVersion
  try {
    Assert-SourceVersionEquals $script:BadVersion
    Invoke-Package "$($script:BadVersion) 打包"
    $goodZip = Get-DistZip $script:BadVersion
    Assert (Test-Path $goodZip) "得到 $goodZip"
  } finally {
    Set-SourceVersion $script:BadVersion $script:BaseVersion
    Assert-SourceVersionEquals $script:BaseVersion
    foreach ($rel in $script:VersionFiles) {
      $now = Get-Sha256 (Join-Path $script:Root $rel)
      if ($now -ne $before[$rel]) { Fail "$rel 改回后与基线不一致（$now != $($before[$rel])）" }
    }
    Ok '三处版本号已改回 alpha.3，且文件哈希与改前逐字节一致'
  }

  Step '阶段 6b 故意打坏引擎，但让校验通过'
  $work = Join-Path $script:E2E "build-$($script:BadVersion)"
  if (Test-Path $work) { Remove-Item -Recurse -Force $work }
  New-Item -ItemType Directory -Path $work -Force | Out-Null
  Expand-Archive -LiteralPath (Get-DistZip $script:BadVersion) -DestinationPath $work -Force
  $badCore = Join-Path $work 'core\termdeck-core.exe'
  $garbage = New-Object byte[] 200
  for ($i = 0; $i -lt $garbage.Length; $i++) { $garbage[$i] = 0x58 }  # 200 字节 'X'：不是合法 PE
  Write-Bytes $badCore $garbage
  Assert ((Get-Item $badCore).Length -eq 200) 'core\termdeck-core.exe 已替换成 200 字节垃圾'
  $badCoreSha = Get-Sha256 $badCore
  Info "坏引擎 sha256 = $badCoreSha"

  $badZip = Join-Path $script:FeedDir "TermDeck-$($script:BadVersion)-Windows-x64.zip"
  if (Test-Path $badZip) { Remove-Item -Force $badZip }
  Compress-Archive -Path (Join-Path $work '*') -DestinationPath $badZip -CompressionLevel Optimal -Force
  Ok "重新压缩（同名）→ $badZip"
  $badZipSha = Get-Sha256 $badZip
  Info "坏包 sha256 = $badZipSha"

  # 重算 SHA256SUMS：必须让校验通过，这样测到的才是「启动失败回滚」，而不是「校验失败」。
  Write-FeedChecksums
  Write-Releases @($script:BadVersion, $script:TargetVersion)
  $State = Start-FeedServer $State
  Save-State $State
  Add-Timeline '阶段6' '把 200 字节垃圾引擎打进 alpha.5 并重算 SHA256SUMS' "bad zip sha256=$badZipSha（校验可通过）" $badZip

  $session = Connect-App $State
  $version = Invoke-Api -Path '/api/version' -Session $session
  Assert ($version.Status -eq 200 -and [string]$version.Json.version -eq $script:TargetVersion) "升级后实例版本 = $($version.Json.version)"

  $check = Invoke-Api -Path '/api/update/check' -Session $session
  Assert ($check.Status -eq 200) "GET /api/update/check = 200"
  Assert ([string]$check.Json.latestVersion -eq $script:BadVersion) "latestVersion = $($check.Json.latestVersion)（期望 $($script:BadVersion)）"
  Add-Timeline '阶段6' 'GET /api/update/check' "latestVersion=$($check.Json.latestVersion)" '（见 evidence\timeline.jsonl）'

  $prepare = Invoke-Api -Method POST -Path '/api/update/prepare' -Session $session
  Assert ($prepare.Status -eq 200) "POST /api/update/prepare = 200（坏包通过 SHA-256 校验，符合预期）"
  Assert ([string]$prepare.Json.version -eq $script:BadVersion) "prepare.version = $($prepare.Json.version)"
  Assert ([string]$prepare.Json.packageSha256 -eq $badZipSha) "packageSha256 与坏包实际哈希一致"
  Add-Timeline '阶段6' 'POST /api/update/prepare' "200 version=$($prepare.Json.version) sha256=$($prepare.Json.packageSha256)" '（见 evidence\timeline.jsonl）'

  $apply = Invoke-Api -Method POST -Path '/api/update/apply' -Session $session
  Assert ($apply.Status -eq 202) "POST /api/update/apply = 202"
  Add-Timeline '阶段6' 'POST /api/update/apply' '202（引擎将退出，由启动器换文件）' '（见 evidence\timeline.jsonl）'

  Info '每秒轮询 /api/version，最多 60 秒，期望最终停在 alpha.4'
  $timeline = Poll-VersionUntil $session 60 {
    param($c)
    # 停条件：先观测到引擎下线（说明真的换了文件并试图重启），之后才认「报回 alpha.4」。
    $c.sawDown -and $c.observed -eq "version=$($script:TargetVersion)"
  } '回滚'
  [System.IO.File]::WriteAllText((Join-Path $script:EvidenceDir 'rollback-timeline.json'), ($timeline | ConvertTo-Json -Depth 4), $script:Utf8)
  Add-Timeline '阶段6' '轮询 GET /api/version' "末次采样：$($timeline[$timeline.Count - 1].observed)（共 $($timeline.Count) 次）" (Join-Path $script:EvidenceDir 'rollback-timeline.json')

  $final = Invoke-Api -Path '/api/version' -Session $session
  Assert ($final.Status -eq 200) "终态 GET /api/version = 200"
  Assert ([string]$final.Json.version -eq $script:TargetVersion) "终态 version = $($final.Json.version)（回滚守住了旧版本）"

  $lastErrorPath = Join-Path $script:DataDir 'updates\last-error.json'
  $deadline = (Get-Date).AddSeconds(15)
  while ((Get-Date) -lt $deadline -and -not (Test-Path $lastErrorPath)) { Start-Sleep -Milliseconds 300 }
  Assert (Test-Path $lastErrorPath) 'data\updates\last-error.json 存在'
  $lastErrorText = [System.IO.File]::ReadAllText($lastErrorPath)
  $lastError = Convert-JsonSafe $lastErrorText
  Info "last-error.json = $lastErrorText"
  Assert ($null -ne $lastError) 'last-error.json 可解析'
  Assert ([string]$lastError.stage -eq 'verify') "last-error.stage = $($lastError.stage)"
  Assert (@('start_failed', 'version_mismatch') -contains [string]$lastError.reason) "last-error.reason = $($lastError.reason)（期望 start_failed 或 version_mismatch）"
  Copy-Item -Force $lastErrorPath (Join-Path $script:EvidenceDir 'last-error.json')
  Add-Timeline '阶段6' '读取 data\updates\last-error.json' ("stage=$($lastError.stage) reason=$($lastError.reason)") (Join-Path $script:EvidenceDir 'last-error.json')

  # 回滚后 applied.json 应被撤掉（否则界面会谎称已升级）。
  Assert (-not (Test-Path (Join-Path $script:DataDir 'updates\applied.json'))) '回滚后 applied.json 已被撤掉'

  $marker = Get-Content -LiteralPath (Join-Path $script:DataDir $script:MarkerName) -Raw
  Assert ($marker -eq $script:MarkerValue) "data\$($script:MarkerName) 仍为 $($script:MarkerValue)"

  $owner = Get-PortOwnerProcess $script:AppPort
  if ($owner) { $State['enginePid'] = $owner.Pid }
  Save-State $State
  Ok '回滚链路通过'
  return $State
}

# ---------------------------------------------------------------- 阶段 7

function Invoke-Cleanup($State) {
  Step '阶段 7 收尾'
  Info "结束演练实例（端口 $($script:AppPort)）"
  try { Stop-App $State | Out-Null } catch { Warn "停止实例时出错：$($_.Exception.Message)" }

  Info "结束静态发布源（端口 $($script:FeedPort)）"
  try { Stop-FeedServer $State | Out-Null } catch { Warn "停止发布源时出错：$($_.Exception.Message)" }

  # 两个端口都必须真的空出来：否则下一次演练会起在别人的端口上。
  Start-Sleep -Milliseconds 500
  Assert (-not (Test-PortListening $script:AppPort)) "端口 $($script:AppPort) 已释放"
  Assert (-not (Test-PortListening $script:FeedPort)) "端口 $($script:FeedPort) 已释放"
  Assert (-not (Test-PortListening $script:DefaultPort)) "默认端口 $($script:DefaultPort) 未被占用（演练没有碰它）"

  # 证据留档：即使回滚撤掉了 applied.json，stage 5 的副本仍在 evidence 下。
  $keep = @(
    @{ Src = (Join-Path $script:DataDir 'updates\applied.json'); Name = 'applied.json' },
    @{ Src = (Join-Path $script:DataDir 'updates\last-error.json'); Name = 'last-error.json' }
  )
  foreach ($k in $keep) {
    if (Test-Path $k.Src) {
      Copy-Item -Force $k.Src (Join-Path $script:EvidenceDir $k.Name)
      Info "留档 $($k.Name) → $(Join-Path $script:EvidenceDir $k.Name)"
    }
  }
  foreach ($f in @($script:AppLog, $script:AppErrLog, $script:FeedLog, $script:FeedErrLog)) {
    if (-not (Test-Path $f)) { continue }
    try { Copy-Item -Force $f (Join-Path $script:EvidenceDir (Split-Path -Leaf $f)) }
    catch { Warn "复制日志 $(Split-Path -Leaf $f) 失败（忽略）：$($_.Exception.Message)" }
  }

  Step '阶段 7b 源码回基线'
  Assert-SourceVersionEquals $script:BaseVersion
  Assert-NoVersionLeftovers '阶段7b'
  foreach ($rel in $script:VersionFiles) {
    $now = Get-Sha256 (Join-Path $script:Root $rel)
    Assert ($now -eq [string]($State['baselineHashes'][$rel])) "$rel 与基线哈希一致（$now）"
  }

  Step '阶段 7c 把 bin/dist 也还原到基线构建'
  Invoke-Package '收尾基线重建'
  Assert (Test-Path (Get-DistZip $script:BaseVersion)) "基线 zip 已重建：$(Get-DistZip $script:BaseVersion)"

  Add-Timeline '阶段7' "Stop-Process（端口 $($script:AppPort) / $($script:FeedPort)）" '两个端口都已释放' $script:EvidenceDir
  Add-Timeline '阶段7' '源码与构建产物回基线' "三处版本号 = $($script:BaseVersion)，无 alpha.4/5 残留" '（本脚本输出）'
  Ok '收尾完成'
  return $State
}

# ---------------------------------------------------------------- 状态

function Show-Status($State) {
  Step '当前状态'
  Info "仓库根：$($script:Root)"
  Info "安装根：$($script:AppRoot)"
  $appUp = Test-PortListening $script:AppPort
  $feedUp = Test-PortListening $script:FeedPort
  $ver = ''
  if ($appUp) {
    $r = Invoke-Api -Path '/api/version' -TimeoutSec 5
    if ($r.Status -eq 200 -and $r.Json) { $ver = [string]$r.Json.version }
  }
  Info "端口 $($script:AppPort)：$(if ($appUp) { "在监听，version=$ver" } else { '空闲' })"
  Info "端口 $($script:FeedPort)：$(if ($feedUp) { '在监听' } else { '空闲' })"
  if (Test-Path (Join-Path $script:DataDir 'updates')) {
    Info "updates 目录："
    Get-ChildItem (Join-Path $script:DataDir 'updates') | ForEach-Object { Info "  $($_.Name)" }
  }
}

# ---------------------------------------------------------------- 主流程

function Invoke-All {
  $state = Read-State
  if (-not $state['adminPassword']) {
    # 演练口令随机生成，只落在 tmp\e2e\state.json（被 .gitignore 排除），不进脚本源码。
    $raw = New-Object byte[] 18
    $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    $rng.GetBytes($raw)
    $rng.Dispose()
    $state['adminPassword'] = [Convert]::ToBase64String($raw).Replace('+', 'A').Replace('/', 'B').TrimEnd('=')
  }
  Init-EvidenceFiles
  try {
    Invoke-Preflight
    $state = Invoke-SetupBaseInstall $state
    $state = Invoke-BuildTargetRelease $state
    $state = Invoke-FeedSetup $state
    $state = Invoke-StartInstance $state
    $state = Invoke-Upgrade $state
    $state = Invoke-RollbackDrill $state
    $state = Invoke-Cleanup $state
    Save-State $state
    Write-Host ''
    Write-Host '演练全部通过。' -ForegroundColor Green
    Write-Host "证据目录：$script:EvidenceDir" -ForegroundColor Green
  } catch {
    Write-Host ''
    Write-Host "演练中断：$($_.Exception.Message)" -ForegroundColor Red
    Write-Host "证据目录：$script:EvidenceDir" -ForegroundColor Yellow
    try { Save-State $state } catch { }
    throw
  }
}

switch ($Stage) {
  'All' { Invoke-All }
  'Status' { Show-Status (Read-State) }
  'Setup' {
    $state = Read-State
    if (-not $state['adminPassword']) {
      $raw = New-Object byte[] 18
      $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
      $rng.GetBytes($raw)
      $rng.Dispose()
      $state['adminPassword'] = [Convert]::ToBase64String($raw).Replace('+', 'A').Replace('/', 'B').TrimEnd('=')
    }
    Init-EvidenceFiles
    try {
      Invoke-Preflight
      $state = Invoke-SetupBaseInstall $state
      $state = Invoke-BuildTargetRelease $state
      $state = Invoke-FeedSetup $state
      $state = Invoke-StartInstance $state
      Save-State $state
      Write-Host ''
      Write-Host 'Setup 阶段完成。' -ForegroundColor Green
    } catch {
      Write-Host "Setup 失败：$($_.Exception.Message)" -ForegroundColor Red
      try { Save-State $state } catch { }
      throw
    }
  }
  'Upgrade' {
    Init-EvidenceFiles
    $state = Read-State
    try {
      $state = Invoke-Upgrade $state
      Save-State $state
      Write-Host ''
      Write-Host 'Upgrade 阶段完成。' -ForegroundColor Green
    } catch {
      Write-Host "Upgrade 失败：$($_.Exception.Message)" -ForegroundColor Red
      try { Save-State $state } catch { }
      throw
    }
  }
  'Rollback' {
    Init-EvidenceFiles
    $state = Read-State
    try {
      $state = Invoke-RollbackDrill $state
      Save-State $state
      Write-Host ''
      Write-Host 'Rollback 阶段完成。' -ForegroundColor Green
    } catch {
      Write-Host "Rollback 失败：$($_.Exception.Message)" -ForegroundColor Red
      try { Save-State $state } catch { }
      throw
    }
  }
  'Cleanup' {
    Init-EvidenceFiles
    $state = Read-State
    try {
      $state = Invoke-Cleanup $state
      Save-State $state
      Write-Host ''
      Write-Host 'Cleanup 阶段完成。' -ForegroundColor Green
    } catch {
      Write-Host "Cleanup 失败：$($_.Exception.Message)" -ForegroundColor Red
      throw
    }
  }
}
