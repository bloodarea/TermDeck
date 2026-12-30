# TermDeck 兼容性参考

文档语言：中文

适用版本：**0.3.0-alpha.5**（`internal/api/server.go:30`）

本文说明三件事：后端跑在哪个操作系统上会得到什么能力、每种远程协议到底支持到哪一步、浏览器需要具备哪些现代 API。文中「已实现」指代码路径完整并有对应测试；「已实现未验证」指代码完整但验证只到单元/仿真层，没有真实外部目标；「不支持」指代码里根本不存在该路径。

相关文档：[HTTP 与 WebSocket 接口](./http-api.md) · [配置项与环境变量](./configuration.md)

---

## 1. 平台支持矩阵

TermDeck 后端是单个 Go 进程，SSH/Telnet/SFTP 等协议实现与操作系统无关；真正按平台分叉的只有四处：本地终端、监控采样、保险库的 DPAPI 模式、串口设备命名。

| 能力 | Windows 后端 | Linux / macOS 后端 | 依据 |
| --- | --- | --- | --- |
| 本地终端（`protocol=local`） | 可用，基于 ConPTY | **不可用**，直接返回错误 | `internal/localterm/local_windows.go:28`–`51`；`internal/localterm/local_other.go:14`–`20` |
| 本地终端可用性探测 | 由 `conpty.IsConPtyAvailable()` 判定 | 恒为不支持 | 同上 |
| 远程 SSH 终端 | 可用 | 可用 | `internal/terminal/terminal.go:103`–`144` |
| Telnet | 可用 | 可用 | `internal/telnet/telnet.go:184`–`191` |
| 串口 | 可用（设备名如 `COM3`） | 可用（设备名如 `/dev/ttyUSB0`） | `internal/serial/serial.go:100`–`113` |
| SFTP 与传输 | 可用 | 可用 | `internal/sftp/sftp.go:41`–`50` |
| 端口转发（local/remote/dynamic） | 可用 | 可用 | `internal/ssh/forward.go` |
| X11 转发 | 代码可用，但没有 X server 时转发会失败并告警 | 可用（依赖 `DISPLAY`/`XAUTHORITY`） | `internal/ssh/x11.go:136`、`:326`–`354` |
| 监控：回环目标 | 用本地原生 API 采样（PowerShell + Win32） | 不用本机采样，走 SSH 远端 | `internal/monitor/monitor.go:74`–`77`；`internal/monitor/collect_windows.go:13`–`26` |
| 监控：非回环目标 | 经 SSH 远端采集：Linux 读 `/proc`，Windows 走 PowerShell + Win32，其他系统不采集 | 同左 | `internal/monitor/monitor.go:141`–`152`；`internal/monitor/collect_windows_remote.go:1`–`4` |
| 保险库 `convenience` / `strict` 模式 | 可用（依赖 Windows DPAPI） | **不可用**，返回 `422 dpapi_unsupported` | `internal/vault/modes.go:30`–`32`、`:61`–`70` |
| 保险库 `standard` 模式 | 可用 | 可用 | 同上 |
| 启动时非回环告警 | 有 | 有 | `cmd/termdeck/main.go:32`–`34` |

### 1.1 非 Windows 上的本地终端

`internal/localterm/local_other.go` 是一个完整的「拒绝实现」：`Check()` 与 `Open()` 都返回

```
local terminal unsupported: Windows ConPTY is required
```

没有降级为 PTY、没有退回 `sh -c`。因此 `protocol=local` 的会话在非 Windows 后端上连接测试返回 `ok:false` 且 `error.code=local_unavailable`，实际开终端时以 `terminal.error`（`code=connect_failed`）呈现。

### 1.2 Windows 本地终端的边界

| 项 | 值 | 依据 |
| --- | --- | --- |
| 允许的 shell | `cmd`/`cmd.exe`、`powershell`/`powershell.exe` | `internal/localterm/local_windows.go:36`–`43` |
| 默认 shell | `cmd.exe` | `:33`–`35` |
| 工作目录 | `options.cwd`，可为空 | `:61`–`62` |
| 启动参数 | 只传可执行文件路径，不拼接用户命令行 | `:62` |
| 尺寸 | 由 `cols`/`rows` 决定初始 ConPTY 尺寸，可 resize | `:83` |

shell 选择是**可执行文件白名单**而不是用户自定义命令行，这是刻意的安全边界（文件头注释 `internal/localterm/local_windows.go:5`）。

---

## 2. 远程连接协议

### 2.1 SSH

| 项 | 支持情况 | 依据 |
| --- | --- | --- |
| 密码认证 | 支持（`authType=password`） | `internal/ssh/hub.go:150`–`151` |
| 私钥认证 | 支持（`authType=privatekey`），可带私钥口令 | `internal/ssh/hub.go:156`–`171` |
| 交互式认证 | 支持（`authType=interactive`），对所有提问统一用会话口令作答 | `internal/ssh/hub.go:152`–`155` |
| 主机密钥校验 | 强制校验，未知/变更分别返回 `hostkey_unknown`/`hostkey_changed`，需显式信任或替换 | `internal/ssh/hub.go:100`–`104`、`:106`–`112` |
| 连接超时 | 8 秒（连接测试为 5 秒） | `internal/ssh/hub.go:251`、`:274` |
| 终端类型 | `xterm-256color`，回显开启，速率 14400 | `internal/terminal/terminal.go:132` |
| 会话复用 | 同一会话在配置未变时复用底层连接 | `internal/ssh/hub.go:239`–`248` |
| 连接保活/keepalive | **不存在**：`ClientConfig` 里没有 keepalive 设置，也没有定时发送请求 | — |
| 多因素（keyboard-interactive 多轮挑战） | 只按同一口令回答，无逐轮交互 UI | `internal/ssh/hub.go:152`–`155` |

主机密钥保存在 SQLite 的已知主机表里（`internal/store/knownhosts.go`），不读写 `~/.ssh/known_hosts`。

### 2.2 Telnet

| 项 | 支持情况 | 依据 |
| --- | --- | --- |
| 传输 | 纯 TCP，连接超时 8 秒 | `internal/telnet/telnet.go:185` |
| 协商 | 实现 IAC 解析与 `BINARY`/`SGA`/`NAWS` 三项 | `internal/telnet/telnet.go:24`–`31`、`:91` |
| 窗口尺寸 | 通过 NAWS 发送 `cols`/`rows`，resize 生效 | `internal/telnet/telnet.go:74`–`100` |
| 其他选项 | 一律拒绝（`WONT`/`DONT`） | `internal/telnet/telnet.go:91`–`100` |
| 加密 | **不支持**：没有 TLS/`telnets` | 代码中无 TLS 分支 |
| 认证 | **不支持**：创建/更新时携带 `credential` 直接 `422`；`authType` 会被清空 | `internal/session/sqlite.go:262`–`273`、`:125`–`127` |
| 连接测试 | `telnet.Probe`，3 秒超时，看到任意输出即算成功 | `internal/telnet/probe.go:32`–`45` |

Telnet 会话只使用 `host` 与 `port`：落库时非 SSH 协议携带凭据会被拒绝，连接测试接口对非 SSH 协议也会拒绝携带 `credential`（`internal/api/knownhosts_api.go:184`–`188`）。

### 2.3 串口

| 项 | 支持情况 | 依据 |
| --- | --- | --- |
| 实现库 | `go.bug.st/serial` | `internal/serial/serial.go:12` |
| 必填 | `options.serialPort`，如 `COM3` | `:36`–`40` |
| 波特率 | 仅 `9600`/`19200`/`38400`/`57600`/`115200`，默认 `115200` | `:41`–`54` |
| 数据位 | 5–8，默认 8 | `:55`–`59` |
| 停止位 | 1 或 2，默认 1 | `:60`–`67` |
| 校验 | `none`/`odd`/`even`，默认 `none` | `:68`–`77` |
| 流控 | 只接受 `flowControl=none`（显式设为其他值即报错） | `:78`–`80` |
| 窗口尺寸 | **无效**：串口通道的 resize 回调为 `nil`，调用被静默忽略 | `internal/serial/serial.go:112`；`internal/transport/stream.go:40`–`45` |
| 探测 | `serial.Probe` 实际打开并立即关闭设备 | `internal/serial/serial.go:85`–`98` |

`internal/serial/serial.go` 明确不做「假装打开成功」：设备不存在、权限不足、被独占都会返回可读错误。

### 2.4 SFTP

| 项 | 支持情况 | 依据 |
| --- | --- | --- |
| 客户端库 | `github.com/pkg/sftp`（SFTP v3 会话语义由该库实现） | `internal/sftp/sftp.go:16` |
| 可用会话 | 仅 `protocol=ssh`；其他协议 `422` | `internal/api/sftp_api.go:86`–`89` |
| 操作集 | `list`/`read`/`write`/`mkdir`/`rename`/`chmod`/`delete`/`copy` | `internal/api/sftp_api.go:99`–`103` |
| 文本读写上限 | 1 MiB（`TextLimit`） | `internal/sftp/sftp.go:28` |
| 浏览器上传 | 网页按 4 MiB 分块，支持暂停与继续，断点闲置 24 小时过期；不设固定总大小上限。旧单次 multipart 入口已移除，不带 `resume` 返回 404 | `internal/api/resume_upload.go`、`internal/api/upload_api.go` |
| 参数化上传 | 根内单个普通文件或递归子目录。预览上限 10,000 项、64 层，根内相对路径最多 4096 字节 | `internal/api/path_plan.go` |
| 双栏断点续传 | 非覆盖上传和下载可暂停、继续，恢复时完整校验已确认前缀或所有已完成的并行分块。暂停记录最多 256 条、闲置 24 小时回收，两种断点均不跨引擎重启保留 | `internal/transfer/copy_checkpoint.go`、`internal/transfer/parallel.go` |
| 符号链接 | 路径任一段是符号链接即拒绝（`forbidden`），递归复制不跟随链接 | `internal/sftp/sftp.go:102`–`124` |
| 路径穿越 | `..` 越界与反斜杠/NUL 直接拒绝 | `internal/sftp/sftp.go:53`–`64` |
| 本地根 | `TERMDECK_LOCAL_ROOT`，`.tmp` 为保留目录 | `internal/sftp/local.go:3`、`:41` |
| 并发 | 双栏任务共用每会话 2 个传输槽位、全局 1000 条任务记录，暂停记录单独限额。浏览器分块上传独立使用全局 8 个初始化与写块处理槽 | `internal/transfer/transfer.go`、`internal/api/resume_upload.go` |

`entry` 里的 `owner`/`group` 只在服务端返回 `*sftp.FileStat` 时填充，否则为空串（`internal/sftp/sftp.go:93`–`99`）。

---

## 3. 高级连接能力现状

| 能力 | 状态 | 说明 | 依据 |
| --- | --- | --- | --- |
| HTTP 代理（CONNECT） | 已实现 | 支持 `Proxy-Authorization: Basic`；含单元测试 `TestProxyHandshakes` | `internal/ssh/chain.go:51`–`71`；`internal/ssh/chain_test.go:131` |
| SOCKS5 代理 | 已实现 | 支持无认证与用户名/口令两种方法 | `internal/ssh/chain.go:73`–`110` |
| 代理失败不回落直连 | 已实现 | 有专门测试 `TestProxyNoDirectFallback` | `internal/ssh/chain.go:4`；`internal/ssh/chain_test.go:176` |
| 跳板（单跳） | 已实现 | 先连跳板、在跳板上 `DialContext` 到目标；跳板主机密钥同样强制校验 | `internal/ssh/chain.go:170`–`235` |
| 多级跳板 | **不支持** | `options.jump` 只有一个端点 | `internal/session/advanced.go:18`–`25` |
| 跳板私钥口令 | **不支持** | 凭据结构里只有 `jumpPassword`/`jumpPrivateKey`，没有 jump passphrase | `internal/session/sqlite.go:19`–`26` |
| 本地端口转发（`local`） | 已实现 | 监听端强制回环；有测试 `TestForwardRejectsNonLoopbackListener` | `internal/ssh/forward.go:81`–`85`；`internal/ssh/forward_test.go:160` |
| 远端端口转发（`remote`） | 已实现 | 依赖服务端 `tcpip-forward`；服务端拒绝时返回 `forward_failed` | `internal/ssh/forward.go:115`–`131` |
| 动态转发 / SOCKS5 服务端（`dynamic`） | 已实现 | 可选用户名口令，监听端强制回环 | `internal/ssh/forward.go:96`–`106`；`internal/ssh/socks5.go` |
| 转发端到端验证 | 已实现未验证 | 真实目标测试需显式设置 `TERMDECK_R5_TARGET`，否则跳过 | `internal/ssh/forward_live_test.go:20`–`23` |
| X11 转发 | 已实现未验证 | 需会话 `options.x11=true`；用 `MIT-MAGIC-COOKIE-1`，本地无 X server 时仅告警、终端不受影响 | `internal/ssh/x11.go:326`–`354`、`:28`；测试全部用进程内 SSH 对端，无真实 X server（`internal/ssh/x11_test.go:1`–`3`） |
| 高级连接整体端到端 | 已实现未验证 | `advanced_integration_test.go` 需 `TERMDECK_R5_TARGET` 才运行 | `internal/ssh/advanced_integration_test.go:3` |

补充：

- 转发是**运行时资源**，不写入数据库，进程重启即全部消失（`internal/api/advanced_api.go:3`）。
- 建立/关闭转发、X11 成功/失败都会写审计（`internal/api/advanced_api.go:137`–`142`；`internal/ssh/x11.go:331`–`345`）。
- 删除会话、替换主机密钥、`backup/restore` 恢复都会主动关闭受影响的转发与连接（`internal/api/sessions_api.go:178`–`180`；`internal/api/knownhosts_api.go:94`–`96`；`internal/api/round6_api.go:120`–`140`）。

---

## 4. 浏览器要求

前端是标准 ESM 单页应用（`web/index.html:28`、`web/tsconfig.json` 的 `target: ES2022`），依赖以下浏览器能力。**只列代码里确实用到的**。

| 能力 | 用途 | 出现位置 | 大致最低版本（推断） |
| --- | --- | --- | --- |
| `WebSocket`（含 `wss:`） | 终端唯一传输 | `web/src/lib/ws.ts:12`–`15` | 任意现代浏览器 |
| `TextEncoder` | 消息体积校验与 base64 编码 | `web/src/lib/ws.ts:18`、`:26`、`:32` | 任意现代浏览器 |
| `atob` / `btoa` | 终端数据 base64 | `web/src/lib/ws.ts:23`、`:29` | 任意现代浏览器 |
| `ResizeObserver` | 终端容器尺寸跟随 | `web/src/terminal/TerminalView.tsx:144`–`148` | Chrome 64 / Firefox 69 / Safari 13.1 |
| `localStorage` | 主题、终端编码偏好 | `web/src/lib/theme.ts:14`、`:29`；`web/src/terminal/StatusBar.tsx:77`、`:80` | 任意现代浏览器 |
| `navigator.clipboard` | 复制/粘贴 | `web/src/terminal/TerminalView.tsx`、`web/src/panels/SettingsPanel.tsx` | 需安全上下文（HTTPS 或 localhost） |
| `AbortSignal.timeout` | 登录态探测超时 | `web/src/lib/terminalSocket.ts:52` | Chrome 103 / Firefox 100 / Safari 16 |
| `requestAnimationFrame` | 弹窗聚焦 | `web/src/sessions/SessionModal.tsx:259`、`:316` | 任意现代浏览器 |
| `fetch(..., {credentials:'include'})` | 携带 HttpOnly Cookie | `web/src/lib/api.ts:108`–`110` | 任意现代浏览器 |
| CSS `dvh` / `color-mix()` / `:has()` | 弹窗与 SFTP 面板布局 | `web/src/styles/dialogs.css:18`、`:28`；`web/src/styles/sftp-menu.css:4` | Chrome 111 / Safari 16.4 / Firefox 121（推断） |

**没有用到**（已逐项检索确认）：Web Worker、Service Worker、IndexedDB、`crypto.randomUUID`、`crypto.subtle`、`structuredClone`、`BroadcastChannel`、`IntersectionObserver`。

前端依赖固定为 `@xterm/xterm` v6 + `@xterm/addon-fit` + `@xterm/addon-web-links`（`web/package.json`）。没有加载 WebGL 渲染插件，因此不要求 WebGL 支持；渲染器走 xterm 默认实现。

### 4.1 同源与安全上下文

- 所有请求都是同源相对路径（`/api/...`），不读任何后端基地址配置。
- 剪贴板 API 在非安全上下文下会被拒绝；`TerminalView` 对失败会给出权限提示而不是静默失败。
- 明文 HTTP + 非 localhost 访问时：Cookie 不带 `Secure`、剪贴板可能不可用（见 [configuration.md](./configuration.md) 第 4 节）。

---

## 5. 已知限制与不支持项

- 本地终端仅 Windows 可用；非 Windows 后端明确返回「Windows ConPTY is required」，不降级。
- 本地终端的 shell 只能是 `cmd.exe` 或 `powershell.exe`。
- Telnet 不支持 TLS，也不支持任何应用层认证字段。
- Telnet 只协商 `BINARY`/`SGA`/`NAWS` 三个选项，其余一律拒绝。
- 串口只接受固定的五档波特率，且 `flowControl` 只能是 `none`。
- 串口通道的 resize 是静默 no-op，改窗口大小不会影响设备。
- SFTP 文本读写单次上限 1 MiB。大文件上传受目标文件系统、可用空间与配额限制。
- SFTP 路径上任一段是符号链接即拒绝访问，递归复制不跟随链接。
- `.tmp` 是本地文件根的保留目录，不可列出、不可访问。
- 端口转发必须绑定单个 SSH 会话，不能叠加多级跳板；`local`/`dynamic` 的监听地址必须是回环地址。
- 跳板只支持一跳，且跳板私钥不支持口令。
- SSH 没有 keepalive；长空闲连接依赖 TCP 与中间设备行为。
- SSH 交互式认证对所有挑战统一回同一个口令，不支持逐轮输入。
- X11 转发需要本机存在可连的 X server；没有时只告警，转发不可用。
- 监控只支持 Linux 与 Windows 目标；其他系统返回 `status=unavailable` 且 `errors` 为「目标系统非 Linux/Windows，未采集」。
- 保险库 `convenience`/`strict` 模式只在 Windows（DPAPI 可用）上可用。
- 服务端不处理后任何转发头（`X-Forwarded-For` 等），反代后限流与审计看到的是反代地址。
- 全部登录态在进程启动时作废，重启必须重新登录。
- 端口转发、传输任务、终端通道都只存在于进程内存，重启即丢失。
- 一个 WebSocket 连接最多 64 个终端通道，单帧上限 1 MiB。
- 前端只支持同源部署，不支持挂在子路径下的反代。
- 没有 Agent 令牌接口：`POST /api/auth/agent-token` 固定返回 `501`。

---

## 6. 验证状态与复现方式

| 层级 | 覆盖范围 | 如何运行 |
| --- | --- | --- |
| 单元/协议测试 | 路由契约、编解码、SFTP 边界、转发参数校验、X11 线格式 | `go test ./...` |
| 目标相关集成测试 | 真实 SSH/Telnet/串口/转发/X11 | 需显式设置 `TERMDECK_R5_TARGET`、`TERMDECK_PROTOCOL_INTEGRATION=1` 或 `TERMDECK_R6_INTEGRATION=1`，否则自动跳过 |
| 前端契约测试 | 终端信封与重连状态机 | 随 `web` 侧的测试运行（注入 socket/时钟） |

因此本文中凡标「已实现未验证」的能力，都不应被当作已在你的网络环境中可用，必须先用 `POST /api/sessions/test` 与一次真实连接确认。
