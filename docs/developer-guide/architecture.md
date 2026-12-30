# TermDeck 架构概览

> **文档语言：中文**
> 适用版本：0.3.0-alpha.3（见 `internal/api/server.go` 的 `Version` 常量）
> 读者：需要读懂或修改本仓库代码的贡献者。本文只描述当前代码里已实现的行为；标注「尚未实现」的地方是代码中确实不存在的部分。

TermDeck 由两个 Go 可执行文件组成：`TermDeck.exe`（启动器，`cmd/launcher`）负责定位引擎与界面、注入路径、等待引擎退出；`core/termdeck-core.exe`（引擎，`cmd/termdeck`）提供 REST/WebSocket 接口并托管 React 单页前端。浏览器打开即用，不依赖 Electron 或本机客户端。

拆成两个文件的目的不是省体积，而是把**更新单元**分开：启动器几乎不变（用户快捷方式稳定），引擎与界面各自替换即可升级。运行期只有一个引擎进程在监听端口，启动器只是父进程。

---

## 1. 进程与运行时模型

### 1.1 只有一个进程，一个 `http.Server`

入口是 `cmd/termdeck/main.go`，全部依赖在 `main()` 里按固定顺序装配，业务逻辑不写在入口文件里。启动顺序：

| 步骤 | 代码位置 | 说明 |
| --- | --- | --- |
| 1 | `config.Load()` | 默认值叠加环境变量 |
| 2 | `store.Open(cfg.DBPath)` | 打开 SQLite（WAL、外键开、单连接池），执行迁移 |
| 3 | `st.InvalidateAllAuthSessions` | **启动时作废全部登录态**，失败则拒绝启动 |
| 4 | `vault.New(<dataDir>/vault.key)` | 主密钥文件句柄（此时仍是锁定状态） |
| 5 | `auth.New(st, v)` | 认证服务与保险库绑定 |
| 6 | `initializeAdmin(...)` | 首次启动创建管理员并初始化 `vault.key`（见开发指南 §2.4） |
| 7 | `session.NewSQLiteRepo(st, v)` | 会话仓储，加密凭证走 vault |
| 8 | `api.New(cfg, repo, a, st, log)` | 组装 HTTP 处理器、SSH 连接池、指标采集器 |
| 9 | `srv.SetVault(v)` | 应用保险库策略：`convenience` 模式且平台支持时启动即免口令解锁 |
| 10 | `srv.InitializeFiles()` | 初始化本地文件根与传输管理器 |
| 11 | 后台 goroutine | 每分钟 `auth.Cleanup()` 清理过期登录态 |
| 12 | `httpSrv.ListenAndServe()` | 记录 listen/version/webDist 后开始服务 |
| 13 | `SIGINT/SIGTERM` | `Shutdown` 10 秒超时优雅退出 |

`Server` 是唯一的有状态边界（`internal/api/server.go`）：持有会话仓储、认证服务、SSH 连接池、指标采集器、终端管理器表（`map[userID][]*terminal.Manager`）、保险库与登录限流器。

### 1.2 监听地址

- 默认 `127.0.0.1:49467`（`internal/config/config.go` 的 `Default()`）。
- `TERMDECK_LISTEN` 覆盖；不是回环地址时启动日志会 Warn（`main.go`），但不会阻止启动。
- 端口只有一处定义在代码里（`config.Default`），前端代理在 `web/vite.config.ts` 里硬编码同一端口，改一个必须改另一个。
- 可覆盖参数：`TERMDECK_DB`、`TERMDECK_DATA_DIR`、`TERMDECK_WEB`、`TERMDECK_LOG_LEVEL`、`TERMDECK_LOCAL_ROOT`。

### 1.3 静态前端怎么被托管

`Server.Handler()`（`internal/api/server.go`）把请求分成三段，顺序固定：

1. **公开接口**：`/api/health`、`/api/version`、`/api/auth/bootstrap`、`/api/auth/login` 不经过鉴权。
2. **受保护接口**：路径为 `/api`、`/api/...`、`/ws` 的请求走 `auth.RequireAuth(...)`，再进入 `Server.protected`。
3. **其余路径**：交给 `staticHandler()`。

`staticHandler()` 的行为（同一文件）：

- 只接受 GET，其他方法返回 405。
- 若 `cfg.WebDist`（默认 `web/dist`，相对**进程工作目录**）下存在 `index.html`：命中真实文件就按文件返回，否则回退 `index.html`——这就是 SPA 的 history 回退；前端用 `HashRouter`（`web/src/main.tsx`），所以深链接不依赖这个回退也能用。
- 若 `web/dist` 不存在：返回一段纯 HTML「TermDeck 后端已启动 / 前端尚未构建」，即后端可用、前端未构建的中间状态。

前端产物**没有嵌入二进制**，是磁盘上的目录，所以部署时 `web/dist` 必须随可执行文件一起分发并位于正确的工作目录（见 `docs/developer-guide/development.md` 的「常见坑」）。

### 1.4 请求边界上的硬性限制

`Server.Handler()` 里的 `MaxBytesReader` 按路径设上限，`decode()` 强制 `DisallowUnknownFields` 与「不允许尾随 JSON」：

| 路径 | 请求体上限 |
| --- | --- |
| `/api/sessions/import`、`/api/backup/restore` | 2 MiB |
| `POST /api/transfers/upload?resume=…` | 初始化 JSON 限 32 KiB，单块最多 4 MiB；不带 `resume` 的旧单次 multipart 请求返回 404 |
| `PUT /api/local/write`、`PUT /api/sessions/{id}/sftp/write` | 6 MiB + 4 KiB（1 MiB 文本 JSON 转义后可能膨胀约 6 倍） |
| 其他 | 1 MiB |

另有 `withRecover` 兜住 handler panic（返回 500，不打印请求体）、统一 `X-Content-Type-Options: nosniff`、JSON 错误体固定为 `{"error":{"code","message"}}`。WebSocket 侧单独限制单条消息 1 MiB（`terminal.MaxMessageSize`）。

---

## 2. 后端分层

```
浏览器 (React SPA)
   │  fetch / WebSocket，同源 Cookie
   ▼
internal/api        HTTP/WS 边界：路由、鉴权挂载、限长、JSON 解码、错误映射
   │  Go 函数调用（不跨包共享可变全局）
   ▼
领域包                session / ssh / terminal / sftp / transfer / telnet /
                    serial / localterm / monitor / quickcmd / transcript / transport
   │  要落盘或要密钥时才向下
   ▼
internal/store      SQLite：users、auth_sessions、sessions、known_hosts、
                    quick_commands、preferences、audit_log、vault_items
internal/vault      文件主密钥 vault.key：口令派生 KEK 包裹主密钥
```

三条不变量（都能在代码里找到对应实现）：

- **凭证只在后端**。`session.Session` 只有 `CredentialRef` 与 `hasPassword/hasPrivateKey/...` 这类布尔标记（`internal/session/session.go`），明文由 `vault_items` 表加密保存，读取时才由仓储解密，且只在 `internal/ssh` 里交给握手。
- **鉴权在处理器里，不靠前端隐藏**。每个会话相关的地方都先 `s.sessions.Get(ctx, id)`（带 Principal 校验），失败返回 403/404；`agentAllowed` 也在后端判断。
- **错误对外只有公共码**。`ssh.PublicError`、`sftp.ErrorCode`、`apiError` 把内部错误压成固定 code + 中文 message，不把原生路径、远端报错、文件内容带出去。

### 2.1 脱敏链路

隐私扫描由 `internal/privacy` 提供统一规则与流式扫描器，各调用入口按数据用途执行：命令审计先用命令结构规则提取敏感区，再叠加格式扫描；审计库写入时对敏感字段名及普通字符串值扫描，同时保留请求 ID、端口、时间与统计值；会话日志对所有协议统一使用隐私引擎，并加入 Vault 中的精确凭据值，跨写入分块仍由流式扫描器处理；日志下载在读取旧文件时再扫描一次，不原地修改磁盘文件；`internal/configwarning` 扫描保存配置，只生成字段、类别与数量告警，不改写可执行内容。自定义规则由管理员 API 管理并发布为全局规则快照。

---

## 3. 关键数据流

### 3.1 浏览器登录并解锁凭证保险库

```
浏览器                      api                        auth                vault / store
  │  POST /api/auth/login      │                          │                     │
  ├───────────────────────────>│ loginLimiter.retryAfter  │                     │
  │                            ├─────────────────────────>│ Login(user, pass)   │
  │                            │                          ├─ users 表取 hash ──>│
  │                            │                          ├─ 生成 32B token     │
  │                            │                          ├─ 存 SHA-256 摘要 ──>│
  │                            │                          ├─ v.Unlock(password) │
  │                            │<─ token ─────────────────┤   （仅 admin，尽力） │
  │                            ├─ audit "auth.login" ─────────────────────────> │
  │<─ 200 {user} + Set-Cookie ─┤                          │                     │
```

要点：

- 令牌只以摘要形式入库（`auth.digest`），Cookie 名为 `termdeck_session`，`HttpOnly`、`SameSite=Lax`、`MaxAge/Expires` 12 小时（`auth.TTL`），`Secure` 依据本次请求是否真的走 TLS（`r.TLS != nil`），不信任转发头。
- 口令失败 5 次后同一 `(用户名, 对端 IP)` 被锁 60 秒（`internal/api/login_limiter.go`），限流命中会写一条 `auth.login.throttled` 审计；失败/成功都写审计。
- 保险库解锁有三条入口，都属于「拿到主密钥」这件事：
  1. **启动时**：`api.SetVault` 在 `convenience` 模式且平台支持时调用 `UnlockOS()`，写审计 `vault.unlock.os`；失败则保持锁定继续启动。
  2. **管理员登录**：`auth.Login` 在 `role=admin && !agentScoped` 时用登录口令尝试 `v.Unlock(password)`，失败被忽略——登录成功不等于保险库一定解锁。
  3. **恢复码**：`POST /api/auth/unlock-recovery`，要求已登录管理员，与登录共用限流（`internal/api/security_vault.go`）。
- 保险库未解锁时，需要凭证的操作返回 `423 vault_locked`（`apiError` 映射 `vault.ErrLocked`）。代码里没有「退回明文存储」的分支。
- 每次进程重启都会清空 `auth_sessions`，浏览器必须重新登录；这与「主密钥只存在于内存」的模型对齐。
- **启动令牌门禁**（`internal/api/launch_token.go`）让便捷模式具备「本机桌面应用」体验，同时不放弃鉴权：
  1. `api.New` 每次启动生成 32 字节随机令牌（base64url，43 字符），只存在进程内存里；
  2. 启动器打开 `/?t=<tok>`，`launchTokenMiddleware` 命中后调 `auth.IssueLocal` 签发普通会话，写审计 `auth.login.launch_token`；
  3. 页面请求回 `302` 到去掉 `t` 的地址（令牌不留在地址栏与历史里），接口请求把新 Cookie 补进请求头交给 `RequireAuth`；
  4. 没有有效会话也没有正确令牌时：页面返回一张纯 HTML 提示页（403），接口返回 `401 launch_token_required`；
  5. 门禁开关 `Server.tokenGate` 只在「便捷模式 + DPAPI 可用 + 保险库已解锁 + 监听回环」四条同时成立时为真，模式切换后由 `refreshTokenGate` 立即刷新。
- 标准/严格模式不启用门禁：页面照常可达，靠用户名口令登录，行为与之前一致。
- `/api/auth/agent-token` 目前返回 `501 not_implemented`（仅做了管理员校验），Agent 令牌**尚未实现**。

### 3.2 打开一个 SSH 会话并跑起终端

```
浏览器 tab        /ws (gorilla)      terminal.Manager        ssh.Hub         远端
  │ open(tabId,sid)  │                    │                    │              │
  ├─ terminal.open ─>│ 校验 Cookie        │                    │              │
  │                  ├─ manager.Open ────>│ state:connecting   │              │
  │                  │                    ├─ factory(ctx,...) ─>│ Connect(id)  │
  │                  │                    │                    ├─ 解密凭证 ──>│
  │                  │                    │                    ├─ 主机密钥校验│
  │                  │                    │                    ├─ NewSession │
  │                  │                    │                    ├─ RequestPty │
  │                  │                    │                    ├─ Shell ────>│
  │                  │                    │<─ Channel ─────────┤              │
  │<─ terminal.state connected ───────────┤                    │              │
  │<─ terminal.data (base64) ─────────────┤<─ stdout/stderr ───┤<─ 输出 ──────┤
  ├─ terminal.data ─>│ ─ manager.Write ──>│─ 输入队列 ─────────>│─ stdin ─────>│
  ├─ terminal.resize>│ ─ manager.Resize ─>│─ WindowChange ────>│              │
```

握手与通道细节：

- **鉴权在升级之前**：`handleWS` 先读 Cookie 并 `auth.Validate`，失败直接 401，不升级 WebSocket。Origin 采用 gorilla 默认策略（无 Origin 或与请求 Host 完全一致）。
- **一个 WS 连接多路复用多个终端通道**：消息信封为 `{type, sessionId?, channelId?, payload}`（`internal/terminal/terminal.go`）。`terminal.open` 缺 `channelId` 时服务端自动编号 `c1`、`c2`…，缺 `cols/rows` 时默认 120×30；单连接最多 64 个通道，尺寸上限 1000×1000（`ValidSize`）。
- **协议分派**：`handleWS` 组装的工厂是 `advancedFactory(ProtocolFactory(sessions, SSHFactory(hub)))`。`ProtocolFactory` 按 `session.protocol` 选 `ssh`/`telnet`/`serial`/`local`；`advancedFactory` 在外层附加「可选会话日志（transcript）+ 登录脚本」。非 SSH 协议不会去解密 SSH 凭证。
- **连接复用**：`Hub.Connect` 每次都会重新取会话与解密凭证（授权逐次生效），但底层 `*ssh.Client` 按 `updatedAt/host/port/user/authType` 作为键复用并做引用计数；配置变更会导致旧连接被关闭重建。握手整体 8 秒超时。
- **主机密钥**：`Hub.callback` 在握手期比对 `known_hosts`，未知或变更时返回 `hostkey_unknown` / `hostkey_changed` 的 `terminal.error`。前端 `sessions/store.ts` 全局订阅这类错误并挂起 `pendingHostKey`，弹 `web/src/sessions/HostKeyDialog.tsx`，确认后 `POST /api/sessions/{id}/trust-hostkey`。没有静默信任（TOFU）分支。
- **输出方向**：远端 stdout/stderr 汇到同一个 writer，按 32 KiB 分片、base64 编码成 `terminal.data`；WS 侧只有一个写协程，发送队列长度 64，队列满即关闭连接（宁断不阻塞 SSH 读侧）。
- **输入方向**：base64 解码后进入该通道 32 长度的输入队列，由每通道独立协程串行写入远端；队列满返回 `ErrBackpressure`，`handleWS` 直接结束连接。输入不缓存、不重放。
- **断线处理（分两层）**：
  - 远端会话结束：`remote.Wait()` 返回 → 发送 `terminal.exit` 并收尾；前端把该标签置为 `disconnected`，`terminalSocket` 清掉 `connected/sent` 标记。
  - 整条 WS 断开：前端收到 `disconnected` 事件，按 `500ms × 2^n` 退避重连，最多 3 次（`scheduleReconnect`）。重连成功后只对每个通道重发 `terminal.open`，**不重放历史输入**。若连接尚未成功就失败，会先探测 `/api/auth/me`：401 判定登录失效并跳登录页，5xx 提示服务不可用，网络错误不当作鉴权结论。
- **心跳与延迟**：前端每 10 秒发 `terminal.ping`，后端原样回 `terminal.pong`；前端用本地时间差得到 `latencyByTab`，显示在状态栏。
- **前端保活**：`web/src/terminal/TerminalView.tsx` 用模块级 `Map` 缓存每个标签的 xterm 实例，切页只 detach，标签真正关闭才 `dispose`——对应纪律文件里「页面切换不得丢失活跃终端」。

### 3.3 SFTP 传输与断点续传

界面通过 `web/src/sftp/useTransferQueue.ts` 调度任务。传输协议由数据源决定。

| 路径 | 入口 | 数据来源 |
| --- | --- | --- |
| 浏览器分块上传 | `/api/transfers/upload?resume=…` | 文件选择器或拖入的 `File`，使用 `internal/api/resume_upload.go` 的断点记录 |
| 双栏上传与下载 | `POST /api/transfers`（JSON） | `TERMDECK_LOCAL_ROOT` 下的文件与远端文件，由 `internal/transfer` 调度 |

**参数化操作**　`UploadMenu.tsx` 的独立图标打开参数化上传或下载，标题为「参数化操作」，固定当前会话与远端目录。`POST /api/local/upload-plan` 校验会话后通过 `sftp.Local` 递归生成根内只读清单。前端展示统计和目标预览，用户确认后再调用远端列表和建目录接口，最后将普通文件逐个加入双栏传输队列。参数化上传的本地起点和参数化下载的本地终点都限定在 `TERMDECK_LOCAL_ROOT`，其他位置的本地文件需要先移入该目录。清单不会授予后续写权限。

**浏览器分块上传**　`uploadQueue.ts` 通过 `init` 创建或恢复断点，按 4 MiB 顺序发送 `chunk`，以引擎确认的 `offset` 更新进度。引擎把文件写入目标目录的 `.termdeck-<随机值>.part`，最后一块成功后再提交。`pause` 保留暂存，`cancel` 尝试清除暂存。`list` 按调用者和 SSH 会话列出断点，会话被编辑后仍可看到并取消。续传只接受配置未变的会话；暂停和取消不再被配置修订拦截，取消只沿用旧连接，不会连接修改后的新主机。刷新页面后需重新选择原文件，网页核对文件指纹和已确认部分的摘要，引擎也重新读取并核对远端暂存内容。断点闲置 24 小时失效；启动时清理本地 `.tmp`，首次向远端目录上传时清理可识别的遗留暂存文件。

**自适应下载**　双栏下载先复用主连接。文件不超过 2 MiB 或连接上限为 1 时顺序传输。其余下载按 2 MiB 分块，每 4 秒根据新增完成量评估吞吐。预计剩余时间超过一个周期时，尝试将连接数翻倍，受[会话连接上限](../reference/configuration.md#1-环境变量总表)约束。新增连接独立进行 SSH 认证。探测增益不足 10% 或建连失败时撤回该批连接，稳定期吞吐下降超过 10% 时连接数减半并向上取整。退出的连接先写完当前块。回退后等待两个周期再评估扩容。

**双栏断点**　非覆盖上传和下载主动暂停或在已有进度后发生部分传输中断时，状态变为 `paused`。继续时重新检查会话配置并复用原任务 ID。顺序传输校验已确认前缀。并行下载按块保存 SHA-256，恢复前重读远端和本地暂存文件的所有已完成块，包括不连续的块。校验会产生远端读取流量，进度和吞吐采样只计新写入的块。暂停记录最多 256 条，闲置 24 小时后由管理器清理暂存和记录。达到上限时新的暂停请求返回繁忙。双栏和分块上传的断点均保存在引擎内存中。

旧的单次 multipart 上传入口已经移除：`POST /api/transfers/upload` 不带 `?resume` 时返回 `404`，浏览器和客户端统一使用分块上传协议，不设固定总大小上限。

- **双栏进度**：`Manager.emit` 每 ≥100 ms 推一次任务快照。WS 侧在连接建立时订阅传输事件（`handleWS` 内的 `transfers.Subscribe`），每条事件都会**重新校验 Cookie 和该会话权限**，通过后以 `transfer.progress`（无 `channelId`）下发。前端 `sftpStore.applyProgress` 合并到任务列表。也可 `GET /api/transfers?sessionId=...` 回查。
- **取消**：`DELETE /api/transfers/{id}` → `Manager.Cancel` 取消任务 ctx，`context.AfterFunc` 关掉源/目标流以解除阻塞，然后等待流关闭与暂存清理，状态落 `canceled`。出错信息只用公共码，不带远端原始错误。
- **覆盖**：仅双栏任务允许显式传 `overwrite=true`，此时先写一条 `transfer.overwrite` 审计再执行，且不能暂停续传。浏览器分块上传拒绝覆盖同名文件。
- **越界拦截点**：
  - `sftp.Normalize`：拒绝含 `\` 或 NUL 的路径，逐段扫描 `..`，深度为负即 `ErrPathEscapes`。
  - `sftp.Local.checked`：本地侧只接受「服务端根内相对路径」，拒绝绝对路径、盘符、`:`、控制字符；逐段 `Lstat` 拒绝符号链接；`.tmp` 目录保留给传输暂存。
- **文本编辑**：`sftp.TextLimit = 1 MiB` 仅限制文本读写，文件传输不受文本编辑上限约束。
- **失败映射**：`fileError` → `sftp.ErrorCode` 给出 `403 路径越界或禁止访问`、`404 文件不存在`、`409 目标存在或目录非空`、`422 文件参数无效`。

---

## 4. 前端结构

### 4.1 路由与页面

`web/src/main.tsx` 用 `HashRouter` 挂 `App`，路由表在 `web/src/App.tsx`：

| 路由 | 组件 | 说明 |
| --- | --- | --- |
| `/login` | `web/src/pages/LoginPage.tsx` | Cookie 登录；口令只存在组件内存 |
| `/workspace` | `web/src/layouts/AppShell.tsx` | 主工作台：标题栏 + 标签栏 + 侧栏 + 终端区 |
| `/focus/:sessionId` | `web/src/pages/FocusView.tsx` | 最大化：独立浏览器标签页，只渲染一个会话 |
| 其他 | 重定向到 `/workspace` | |

`HomeQuickEntry`（`web/src/pages/HomeQuickEntry.tsx`）是工作台首页视图，由 `useWorkspace().view === 'home'` 驱动，不是独立路由——切换首页/终端由 store 里的 `view` 决定，标签栏不再自己持有视图状态。

### 4.2 布局

| 文件 | 职责 |
| --- | --- |
| `web/src/layouts/AppShell.tsx` | 骨架装配：启动时先 `GET /api/auth/me` 再拉会话列表；侧栏宽度拖拽与折叠（折叠后 42px）；首页/终端视图切换 |
| `web/src/layouts/TitleBar.tsx` | 顶部标题栏与各面板入口（设置、快捷命令、端口转发、会话日志、批量命令、备份） |
| `web/src/layouts/TabBar.tsx` | 首页标签与终端标签；最大化通过 `#/focus/{sessionId}` 打开浏览器新标签页 |

### 4.3 状态管理（zustand）

| store | 文件 | 管什么 |
| --- | --- | --- |
| `useWorkspace` | `web/src/sessions/store.ts` | 会话列表、标签（`Tab`）、`connectionStates`、`viewModes`（ssh/sftp）、`activeTabId`、`split`、`view`、选择模式、`pendingHostKey`、`latencyByTab` |
| `useSftpStore` | `web/src/sftp/sftpStore.ts`（`createSftpStore` 工厂，可注入 API） | 双栏路径与条目、加载/错误状态、剪贴板、传输任务列表、对话框状态 |
| `usePreferences` | `web/src/lib/preferences.ts` | 用户偏好：从 `GET /api/preferences` 读取、`PUT` 局部保存；按白名单键重建并做类型/范围校验（未知键被丢弃） |
| `useTheme` | `web/src/lib/theme.ts` | 明暗主题：写 `<html data-theme>`，并持久化到 localStorage（只存主题值，不存任何凭据） |

约定：**标签 id 与 `sessionId` 不是一回事**（`t1`/`t2` 是标签，`sessionId` 是会话），`connectionStates`、`viewModes`、`latencyByTab` 都以标签 id 为键；同一会话目前只会复用已有标签（`openTab` 命中即激活），多终端同会话属于后续能力。

`terminalSocket`（`web/src/lib/terminalSocket.ts`）是全应用唯一的终端 WebSocket 客户端，store 通过 `terminalSocket.subscribe(...)` 接收事件，因此**隐藏标签也能处理主机密钥确认与连接状态**。

### 4.4 终端渲染层 `web/src/terminal/`

| 文件 | 职责 |
| --- | --- |
| `TerminalView.tsx` | 创建/缓存 xterm 实例，`FitAddon` + `ResizeObserver` 跟随容器尺寸；SSH/SFTP 双视图外壳；剪贴板、搜索、主题重着色 |
| `ViewTabs.tsx` | SSH / SFTP 视图切换 |
| `StatusBar.tsx` | 连接状态灯与文本、延迟、编码选择、批量输入入口 |
| `PaneToolbar.tsx` | 最大化、传输面板、层级、下载、搜索、删除、横纵分屏按钮 |
| `ServerInfoPanel.tsx` | 服务器指标浮层（数据来自 `GET /api/sessions/{id}/metrics`） |
| `EncodingSelect.tsx` | 编码下拉（触发器/列表/选项三段 `data-testid`） |
| `terminalFeedback.ts` | 终端内提示（连接失败、清空输入） |

配色不写死：`readTerminalColors()` 从 CSS 变量 `--terminal-bg/-fg/-cursor/-selection` 读取，主题切换后重新着色而不重建终端。

### 4.5 样式体系

- `web/src/styles/index.ts` 是全局样式入口，按 `tokens → layout → 区域样式` 顺序 import（`tokens.css`、`toast.css`、`layout.css`、`titlebar.css`、`tabbar.css`、`sidebar.css`、`home.css`、`modal.css`、`hostkey.css`）。
- `web/src/styles/tokens.css` 定义全部设计令牌：布局尺寸（`--titlebar-height`、`--session-item-height` 等）与颜色（`--bg-*`、`--text-*`、`--primary`、`--danger`、`--border`…）。暗色是默认，`[data-theme='light']` 覆盖；新增颜色必须两套都给。
- 区域样式各自成文件，就近 import：面板自带（`web/src/panels/SettingsPanel.css`、`completion.css`），页面级（`focus-view.css`、`pane-toolbar.css`、`server-info.css`、`sftp.css` 等）。
- 图标全部是自绘 SVG，集中在 `web/src/icons/index.tsx`。
- 界面文案走 `web/src/lib/i18n.ts`（`useT()`，中英双语，中文键兼作回退），只翻译界面文案，不翻译会话数据与后端错误正文。

### 4.6 网络层

| 文件 | 职责 |
| --- | --- |
| `web/src/lib/api.ts` | `request()`：同源 Cookie、JSON/FormData、错误归一成 `ApiError`；401 时广播 `termdeck:unauthorized`；响应里出现明文凭证直接拒绝 |
| `web/src/lib/ws.ts` | 信封类型与 base64/UTF-8 编解码，逐类型校验 payload（`terminal.data/state/error/exit/ping/pong`），1 MiB 上限 |
| `web/src/lib/terminalSocket.ts` | 单连接多通道客户端：重连退避、心跳、延迟统计、协议错误事件 |
| `web/src/lib/sftp.ts` | SFTP 与本地根 REST 客户端（可注入 transport 做离线测试） |

### 4.7 消息提醒（右上角 toast）

界面上的状态反馈统一走 sonner，右上角浮层，不再用内联横条或页面内浮块。

| 位置 | 职责 |
| --- | --- |
| `web/src/lib/toast.tsx` | 唯一出口 `tdToast`：`success`/`error`/`info`/`warning` 自动消失；`sticky` 常驻（`duration=Infinity`，只有点「关闭」才消失）；`dismiss`/`reset` 管理常驻提示的生命期 |
| `web/src/App.tsx` | 全局挂一个 `<Toaster position="top-right" offset={48} theme={…}>`，放在路由之外，切页面不丢提示；`offset` 让开 40px 标题栏 |
| `web/src/styles/toast.css` | 把 sonner 的 CSS 变量映射到设计令牌（`--bg-modal`/`--text-primary`/`--border`），并按语气加 3px 左强调边 |

约定：

- 组件不要自造提示条；临时反馈用 `tdToast.success/error/info`，需要用户确认才消失的用 `tdToast.sticky(id, …)`。
- 每条提示的正文与「关闭」按钮都要带 `data-testid`（正文 `testId`、关闭 `dismissTestId`），Agent 依赖它们定位。
- 「初始口令」与「导入结果」是常驻提示：不自动消失，点击关闭后本页不再自动弹回；`tdToast.reset(id)` 供下一次真实事件重新弹出。
- 覆盖 sonner 样式要把选择器抬到 `[data-sonner-toast][data-styled='true'].td-toast` 以上，CSS 变量覆盖需 `!important`——它运行时注入 `<style>`，后注入的同权重规则会赢。

---

## 5. 扩展落点

### 5.1 新增一个 HTTP 接口

| 步骤 | 改哪个文件 | 说明 |
| --- | --- | --- |
| 1 | `internal/api/server.go` | 在 `Server.protected` 的 `switch` 里加路径；子路径前缀型接口（如 `/api/quick-commands/`）加在 `default` 分支的前缀判断里 |
| 2 | 新建 `internal/api/<area>_api.go` | 处理器放独立文件，文件头写职责与雷点；沿用 `decode()`、`writeJSON()`、`writeErr()`、`apiError()` |
| 3 | 需要新领域逻辑时 | 在对应领域包加方法，不要写在 `api` 包里 |
| 4 | 需要新表/字段时 | `internal/store/store.go` 的 `migrate()` 里追加迁移，并按现有方式提升 `PRAGMA user_version`（当前为 4，`> 4` 会直接拒绝打开） |
| 5 | 写测试 | `internal/api/<area>_api_test.go`，用 `httptest` 直接打 `Server.Handler()` |
| 6 | 前端调用 | `web/src/lib/api.ts` 的 `api` 对象里加方法，类型定义同文件；页面/面板消费 |

注意事项：`decode()` 会拒绝未知字段，前端多传一个字段就是 422；错误体必须走 `writeErr`，否则前端 `request()` 拿不到 `code`。

### 5.2 新增一个会话协议类型

以现有 `telnet`/`serial`/`local` 为例，需要动的地方：

| 层 | 文件 | 具体动作 |
| --- | --- | --- |
| 校验 | `internal/session/session.go` | `Session.Validate()` 的协议 `switch` 加分支（未知协议直接 `ErrInvalid`），非 SSH 协议禁止 proxy/jump |
| 打开 | `internal/terminal/protocol.go` | `ProtocolFactory` 的 `case` 加分支，返回实现 `terminal.Channel`（`Write/Close/Resize/Wait`）的对象 |
| 实现 | 新建 `internal/<proto>/` | 独立包，`Open(ctx, ..., out io.Writer) (transport.Channel, error)`；错误经 `ssh.PublicError` 折算成公共码 |
| 前端类型 | `web/src/lib/api.ts` | `SessionProtocol` 联合类型与 `SessionInput` 联合分支 |
| 前端表单 | `web/src/sessions/` | 参考 `TelnetModal.tsx` / `SerialModal.tsx`，在 `SessionModal.tsx` 里按协议挂载 |
| 限制 | `internal/api/*_api.go`、`internal/ssh/hub.go` | SFTP（`sftp_api.go`、`upload_api.go`）与指标（`metrics_api.go`）在处理器里有显式的「仅 SSH」判断；端口转发没有单独判断，而是由 `Hub.Connect` 拒绝非 SSH 会话。新协议默认被这些能力挡住——想放开必须显式改 |

### 5.3 新增一个前端面板

| 步骤 | 位置 | 说明 |
| --- | --- | --- |
| 1 | 新建 `web/src/panels/YourPanel.tsx` | 组件文件；样式就近放 `web/src/panels/YourPanel.css` 或在 `web/src/styles/` 建区域样式并 import |
| 2 | `web/src/layouts/TitleBar.tsx` | 现有入口都在这里（设置/快捷命令/端口转发/会话日志/批量命令/备份），加一个按钮 + 状态 |
| 3 | 需要全局状态时 | 新建 `create<State>` store；能复用 `useWorkspace`/`useSftpStore` 就不要新建 |
| 4 | 文案 | 在 `web/src/lib/i18n.ts` 的 `dictionary` 里补中英两条 |
| 5 | 交互控件 | 每个可交互元素加稳定 `data-testid`，并在状态变化时给出可读文本 |

面板挂载点不统一是既有事实：`TitleBar.tsx` 管标题栏上的面板，`SessionSidebar.tsx` 直接复用 `panels/PortForwardPanel` 的 `AdvancedPanelFrame`，终端区内的面板则由 `terminal/TerminalView.tsx` 挂（如 `SftpView`）。新增时按「归属哪个区域」选对应宿主文件。

---

## 6. `internal/` 包职责

| 包 | 职责（与代码一致） |
| --- | --- |
| `internal/api` | HTTP/WS 边界：路径分流、鉴权挂载、请求体限长、严格 JSON 解码、错误码映射、静态产物回退；各 REST 处理器（会话、文件、传输、快捷命令、隐私规则、指标、端口转发、日志、备份、分组、保险库、审计） |
| `internal/auth` | 用户与登录态：口令散列校验、令牌（只存 SHA-256 摘要）、12 小时 TTL、`RequireAuth` 中间件、Principal 注入、会话作用域与管理员校验、过期清理 |
| `internal/config` | 默认配置 + 环境变量叠加、`HostPort`/`IsLoopback` 判定 |
| `internal/configwarning` | 扫描保存的会话字段与快捷命令，生成只含字段、类别和数量的敏感内容告警；不保存或回显原文 |
| `internal/localterm` | Windows ConPTY 本地终端（shell 走可执行文件白名单）；非 Windows 明确拒绝而非降级 |
| `internal/monitor` | 指标采集：远端经 SSH 执行命令取值（Windows 目标走 PowerShell `-EncodedCommand`），本机 Windows 另有采样助手；未知指标为 `null`，按会话 + 配置版本缓存 |
| `internal/privacy` | 凭据格式与 PII 扫描、中文上下文识别、自定义规则及 mask/warn/allow/block 策略；支持流式跨块脱敏和全局规则快照 |
| `internal/quickcmd` | 全局命令模板与按用户隔离的偏好；写入与审计同事务，审计不含命令正文 |
| `internal/serial` | 串口设备打开与线路参数校验（`go.bug.st/serial`）；端口缺失返回可读错误，绝不伪造打开成功 |
| `internal/session` | 会话数据模型与字段校验（含协议白名单）、`SQLiteRepo` 持久化、凭证引用与加解密边界、分组/导入导出/备份、高级选项（代理/跳板/登录脚本/日志开关） |
| `internal/sftp` | 远端 POSIX 文件操作（`pkg/sftp`）+ 受限于本地根的文件系统（`os.Root`）；路径归一化、越界与符号链接拒绝、错误码映射、文本读写 1 MiB 上限 |
| `internal/ssh` | SSH 传输层：拨号与代理/跳板链、主机密钥校验与人工确认、连接池与引用计数、端口转发、SOCKS5、X11、一次性 exec |
| `internal/store` | SQLite 打开与迁移（当前 `user_version` 为 4，`>4` 拒绝）、审计写入与自动脱敏、隐私规则持久化、登录态表操作与启动作废、`known_hosts` 持久化、口令散列读写 |
| `internal/telnet` | Telnet IAC 协商的增量解析与 TCP 终端适配；协商字节不进终端输出，写操作串行化 |
| `internal/terminal` | 终端消息协议（信封、9 种消息类型、1 MiB 上限）、通道生命周期管理、输入队列与背压、按协议分派的工厂、登录脚本执行 |
| `internal/transcript` | 会话日志文件写入（受限于根目录、拒绝符号链接），使用统一隐私规则、Vault 精确值与流式扫描脱敏，按会话列出/读取 |
| `internal/transfer` | 有并发上限、可取消的传输任务管理器：私有暂存文件、进度事件、取消语义、失败清理 |
| `internal/transport` | 把「可关闭的读写流」适配成终端通道生命周期（`Close` 必须解除 `Wait` 阻塞） |
| `internal/vault` | 主密钥文件 `vault.key`：argon2id 派生 KEK + AES-GCM 包裹；`convenience`/`standard`/`strict` 三种保护模式与恢复码；v1→v2 原子迁移并保留 `vault.key.v1.bak` |
| `internal/testsupport` | **不是 Go 包，也不入库**：本机开发期可放 `protocol-target/` 这套 Python 协议靶场（`target.py`、`console.py`、`smoke.py`、`requirements.txt`、`README.md`），供手工/联调验证 SSH、Telnet 行为，不参与 `go build` / `go test`；开发结束后整个目录即可删除 |

包之间的依赖方向基本单向：`api → 领域包 → store/vault`；`terminal` 依赖 `ssh`/`telnet`/`serial`/`localterm`/`transport`，但都是通过 `terminal.Channel` 接口收口，所以新增协议不影响 WS 层。
