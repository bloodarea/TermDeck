# TermDeck HTTP 与 WebSocket 接口参考

文档语言：中文

适用版本：**0.3.0-alpha.4**（版本常量在 `internal/api/server.go:30`）。

**本文件是 TermDeck 接口的唯一权威来源。** 其他文档若与本文冲突，以本文为准；本文只描述代码里真实存在的路由、字段与状态码，凡只能推测的语义均显式标注「（推断，未见明确实现）」。

相关文档：[配置项与环境变量](./configuration.md) · [平台与协议兼容性](./compatibility.md)

---

## 1. 鉴权模型

### 1.1 路由分层

`Server.Handler` 先用最大请求体限制包裹整个 mux，然后**在鉴权中间件之前**直接处理四个白名单路径，其余 `/api`、`/api/*` 与 `/ws` 全部落到 `auth.RequireAuth`（`internal/api/server.go:71`–`115`）。

| 路径 | 方法 | 是否需要登录 | 说明 |
| --- | --- | --- | --- |
| `/api/health` | GET | 否 | 存活探测，含版本与运行时长 |
| `/api/version` | GET | 否 | 只返回版本号 |
| `/api/auth/bootstrap` | GET | 否 | 是否仍需初始化（`needsSetup`） |
| `/api/auth/login` | POST | 否 | 用户名口令换登录态 |
| 其余全部 `/api`、`/api/*` | 任意 | **是** | 含 `/api/auth/me`、`/api/auth/logout` |
| `/ws` | GET | **是** | WebSocket 升级前先校验 Cookie |

非 `/api` 且非 `/ws` 的路径不鉴权，直接走 SPA 静态文件回退：`web/dist/index.html` 存在时返回该文件或对应静态资源；不存在时返回一段 HTML 占位文本（`internal/api/server.go:184`–`203`）。

白名单路径若方法不匹配，返回 `405` 并在 `Allow` 头写出唯一允许的方法（`internal/api/server.go:173`–`180`）。

### 1.2 登录态怎么拿

登录成功后由服务端下发 Cookie，**响应体里不含任何 token 明文**（`internal/api/auth_api.go:1`、`:76`）。

| 项 | 值 | 来源 |
| --- | --- | --- |
| Cookie 名 | `termdeck_session` | `internal/auth/auth.go:40` |
| 有效期 | 12 小时（`auth.TTL`），滑动续期 | `internal/auth/auth.go:39`、`:197` |
| 属性 | `Path=/`、`HttpOnly`、`SameSite=Lax`、`Secure` 由 `r.TLS != nil` 决定 | `internal/api/auth_api.go:76` |
| 续期方式 | 每次通过鉴权的请求会重发同值 Cookie 并刷新 `Expires`/`Max-Age` | `internal/auth/auth.go:282`–`291` |

同时支持请求头 `Authorization: Bearer <your-token>`，解析优先级高于 Cookie（`internal/auth/auth.go:250`–`262`）。但登录接口不回传 token，因此**浏览器场景实际只能用 Cookie**；Bearer 分支（推断，未见明确实现）服务于测试或外部集成方自行注入的令牌。

> 注意：`/ws` 的握手只读 Cookie，不读 `Authorization` 头（`internal/api/ws_api.go:37`）。

### 1.3 启动令牌（便捷模式）

便捷保险库模式下没有用户名口令登录界面，改用**每次启动新签发的访问令牌**（`internal/api/launch_token.go`）：

| 项 | 行为 |
| --- | --- |
| 生成 | `api.New` 每次启动生成 32 字节随机数，base64url 编码（43 字符），只存在进程内存 |
| 入口 | `GET /?t=<token>`；命中后签发普通会话 Cookie 并 `302` 到去掉 `t` 的同一地址 |
| 交换 | 令牌不落库、不写日志；换成 `termdeck_session` 后按普通会话校验，审计记录为 `auth.login.launch_token` |
| 失效 | 进程退出即失效；重启后旧链接不可用 |
| 生效条件 | 「便捷模式 + DPAPI 可用 + 保险库已解锁 + 监听回环」四条同时成立；否则退回用户名口令登录 |
| 关闭方式 | `TERMDECK_LAUNCH_TOKEN=0` |
| 无凭证时 | 页面路径返回 403 的提示页；`/api`、`/ws` 返回 `401 launch_token_required` |

接口请求也可以直接带 `?t=<token>`（例如写脚本时），交换逻辑与页面路径一致。

**启动即失效**：进程每次启动都会清空全部登录会话（`cmd/termdeck/main.go:42`–`46`），重启后旧 Cookie 一律无效，必须重新登录。

### 1.3 失效与拒绝的状态码

| 场景 | 状态码 | 响应体 |
| --- | --- | --- |
| 未带登录态 / 令牌无效 / 令牌过期 | `401` | `{"error":{"code":"unauthorized","message":"请先登录"}}` |
| 便捷模式未带启动令牌 | `401` | `{"error":{"code":"launch_token_required","message":"请使用启动 TermDeck 时自动打开的链接访问"}}` |
| 已登录但角色不足（非管理员） | `403` | `{"error":{"code":"forbidden","message":"…"}}` |
| 保险库锁定，无法读写凭证 | `423` | `{"error":{"code":"vault_locked","message":"保险库已锁定：需本机解锁或使用恢复码"}}` |
| 登录失败次数过多 | `429` + `Retry-After` | `{"error":{"code":"throttled","message":"登录失败次数过多，请稍后重试"}}` |

`401` 的响应直接写在中间件里，**不经过**统一错误函数（`internal/auth/auth.go:276`–`281`），但其 JSON 形状与统一错误格式一致。

登录限流以「用户名 + 传输层对端 IP」为键：连续 5 次失败后锁定 60 秒（`internal/api/login_limiter.go:50`–`58`），IP 取自 `r.RemoteAddr`，**不读任何转发头**（`internal/api/login_limiter.go:26`–`35`）。

---

## 2. 通用约定

### 2.1 请求体

- 分块上传接口接收原始二进制分块；旧的单次 multipart 模式已取消。JSON 接口启用 `DisallowUnknownFields()`，并在首个值之后再次解码，出现尾随 JSON 即失败。
- 解析失败统一 `422`，`code` 为 `invalid`，消息固定为 `请求 JSON 无效`。
- 请求体上限由路径决定（`internal/api/server.go:73`–`85`）：

| 路径 | 上限 |
| --- | --- |
| 默认 | 1 MiB |
| `/api/sessions/import`、`/api/backup/restore` | 2 MiB |
| `POST /api/transfers/upload`（不带 `resume`） | 文件流不设固定大小上限，两个文本字段各限 4 KiB |
| `POST /api/transfers/upload?resume=init`、`?resume=chunk` | 初始化 JSON 最多 32 KiB，分块最大 4 MiB，详见 4.6 |
| `PUT /api/local/write`、`PUT /api/sessions/{id}/sftp/write` | 6 MiB + 4096 字节（JSON 转义膨胀余量） |

JSON 请求体超限时返回 `413`，`code` 为 `invalid`。`decode()` 的 `413` 文案固定为「请求体不能超过 1MB」，即使实际上限是 2 MiB 或 6 MiB，也请以上表的阈值为准。

### 2.2 响应体

JSON 接口的成功响应为 `application/json; charset=utf-8`（`internal/api/server.go:216`–`219`）；无内容的成功用 `204`；创建成功多用 `201`。文件下载类接口例外：转录为 `text/plain`，传输产物为 `application/octet-stream`。

所有错误响应形状统一（`internal/api/server.go:221`–`223`）：

```json
{"error": {"code": "not_found", "message": "接口不存在"}}
```

`code` 是稳定的机器可读标识，`message` 是中文提示，可能随版本微调。SSH 连接、转发与主机密钥类错误可能携带扩展字段（`internal/ssh/hub.go:25`–`32`）：

| 字段 | 类型 | 出现条件 |
| --- | --- | --- |
| `code` | string | 必有 |
| `message` | string | 必有 |
| `host` | string | 主机密钥相关错误 |
| `port` | number | 主机密钥相关错误 |
| `keyType` | string | 主机密钥相关错误 |
| `fingerprint` | string | 主机密钥相关错误 |

### 2.3 通用错误码

| `code` | 典型状态码 | 含义 |
| --- | --- | --- |
| `unauthorized` | 401 | 未登录或登录态失效 |
| `launch_token_required` | 401 | 便捷模式要求带启动令牌（见 §1.3） |
| `invalid_credentials` | 401 | 用户名/口令或恢复码错误 |
| `forbidden` | 403 | 角色或会话范围不足 |
| `not_found` | 404 | 资源不存在或路由不存在 |
| `conflict` | 409 | 名称冲突、主机密钥冲突、目标已存在 |
| `invalid` | 422 | 字段校验失败、JSON 无效、请求体超限 |
| `vault_locked` | 423 | 保险库锁定 |
| `throttled` | 429 | 触发限流 |
| `not_implemented` | 501 | 功能位未开放（如 Agent 令牌） |
| `internal` | 500 | 未分类的内部失败 |
| `connect_failed` / `auth_failed` / `hostkey_unknown` / `hostkey_changed` / `proxy_failed` / `forward_failed` | 409 / 502 等 | 连接与转发类失败，见各接口 |

`session.ErrNotFound`→404、`ErrConflict`→409、`ErrInvalid`→422、`auth.ErrForbidden`→403、`vault.ErrLocked`→423，其余→500，映射实现在 `internal/api/server.go:245`–`260`。

---

## 3. 路由总表

表中「登录」列：**否** = 白名单；**是** = 任意已登录用户；**管理员** = 需 `role == "admin"` 且非 agent 作用域（`internal/auth/auth.go:244`–`249`）。

### 3.1 认证与账号

| 方法 | 路径 | 用途 | 登录 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- | --- |
| GET | `/api/health` | 存活探测 | 否 | 无参数 | `200`，`status`/`version`/`uptimeSeconds`/`loopbackOnly` |
| GET | `/api/version` | 版本号（产品 / 数据库结构 / 外壳契约） | 否 | 无参数 | `200`，`version`、`dataVersion`（`store.SchemaVersion`）、`launcherVersion`（启动器注入，独立跑引擎时为空串） |
| GET | `/api/auth/bootstrap` | 是否需要初始化 | 否 | 无参数 | `200`，`{"needsSetup":bool}` |
| POST | `/api/auth/login` | 登录 | 否 | `username`、`password` | `200`，`{"user":{…}}` + 下发 Cookie |
| GET | `/api/auth/me` | 当前用户、初始口令标记、令牌门禁状态 | 是 | 无参数 | `200`，`user`、`defaultPassword`、`passwordNotice`、`tokenGate`（`true` 表示便捷模式的启动令牌门禁已启用） |
| POST | `/api/auth/password-notice` | 确认「初始口令提示」已展示 | 是 | 无参数 | `200`，`{"acknowledged":true}`；幂等，只置本次实例的内存标记，不写审计、不改账号状态 |
| POST | `/api/auth/password` | 修改本人口令 | 是 | `oldPassword`、`newPassword` | `204`；启用恢复码时为 `200` + `recoveryInvalidated` |
| POST | `/api/auth/logout` | 退出并清 Cookie | 是 | 无参数 | `204` |
| POST | `/api/auth/agent-token` | Agent 令牌（未开放） | 管理员 | 无参数 | `501`，`code=not_implemented` |
| GET | `/api/update/check` | 检测更新 | 是 | 无参数 | `200`，`currentVersion`、`latestVersion`、`updateAvailable`、`prerelease`、`releaseUrl`、`publishedAt`；发布源异常为 `502` + `code=update_check_failed` |

### 3.2 会话管理

`POST /api/sessions/test` 与 `/api/sessions/{id}/clone` 等路径都挂在 `/api/sessions` 前缀下，由 `handleSSHRoute` → `handleSessions` 顺序分派（`internal/api/sessions_api.go:14`–`18`、`internal/api/knownhosts_api.go:20`–`31`）。

| 方法 | 路径 | 用途 | 登录 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- | --- |
| GET | `/api/sessions` | 列表 | 是 | 查询参数 `q`（模糊匹配名称/主机/用户名）、`group`（精确分组） | `200`，`{"sessions":[…]}` |
| POST | `/api/sessions` | 新建 | 是 | 会话字段 + 可选 `credential` | `201`，`session` + 顶层 `warnings` |
| GET | `/api/sessions/{id}` | 详情 | 是 | `id` 为会话 ID | `200`，`{"session":{…}}` |
| PUT | `/api/sessions/{id}` | 整体覆盖 | 是 | 同新建；`credential` 省略表示保留原凭据 | `200`，`session` + 顶层 `warnings` |
| PATCH | `/api/sessions/{id}` | 局部更新 | 是 | 仅 `name`/`color`/`group`/`remark`/`agentAllowed`/`encoding` | `200`，`session` + 顶层 `warnings` |
| DELETE | `/api/sessions/{id}` | 删除 | 是 | 无请求体 | `204`，同时关闭该会话的端口转发与 SSH 连接 |
| POST | `/api/sessions/{id}/clone` | 复制 | 是 | `name`（新名字） | `201`，`{"session":{…}}` |
| POST | `/api/sessions/reorder` | 分组内排序 | 是 | `group`、`ids`（必须同组且不重复） | `200`，`{"sessions":[…]}` |
| GET | `/api/sessions/export` | 导出配置 | 管理员 | 查询参数 `ids`（逗号分隔，省略=全部） | `200`，`version`/`exportedAt`/`sessions` |
| POST | `/api/sessions/import` | 导入配置 | 管理员 | 原始 JSON：`version`（必须为 1）、`sessions` | `200`，`created`/`updated`/`skipped`/`errors` |
| GET | `/api/groups` | 分组与计数 | 是 | 无参数 | `200`，`{"groups":[{"name","count"}]}` |
| POST | `/api/groups/rename` | 重命名分组 | 管理员 | `from`、`to` | `200`，`{"ok":true}` |
| POST | `/api/groups/delete` | 删除分组并迁移 | 管理员 | `name`、可选 `moveTo`（缺省迁到「默认」） | `200`，`{"ok":true}` |
| POST | `/api/sessions/test` | 连接测试 | 是 | 见 4.4 | `200`，`ok`/`error`/`fingerprint`/`keyType` |
| GET | `/api/sessions/{id}/hostkey` | 查看已知主机密钥 | 是 | 无参数 | `200`，`known`/`host`/`port`/`keyType`/`fingerprint` |
| POST | `/api/sessions/{id}/trust-hostkey` | 首次信任主机密钥 | 是 | `host`/`port`/`keyType`/`fingerprint` | `204`；密钥不匹配或过期分别为 `422`/`409` |
| PUT | `/api/sessions/{id}/hostkey` | 显式替换主机密钥 | 是 | 同上 | `204`，替换后关闭该会话已建立连接 |

创建、整体更新与 PATCH 更新成功响应均另含顶层 `warnings` 数组，元素形如 `{"field":"loginScript","kind":"github_token","count":1}`。它只报字段、命中类别与数量，不包含匹配原文；无命中时为空数组。警告不改写或阻止 `name`、`remark`、`loginScript`、`presetScript` 的保存。

会话列表对 agent 角色（`role == "agent"` 或 `agentScoped`）自动追加 `agent_allowed=1` 过滤；按 ID 直接访问不允许的会话返回 `403`（`internal/session/sqlite.go:93`–`96`、`:114`–`120`）。

### 3.3 端口转发与会话日志（会话附属资源）

| 方法 | 路径 | 用途 | 登录 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- | --- |
| GET | `/api/portforwards` | 列转发 | 是 | 可选 `sessionId` | `200`，`{"forwards":[…]}` |
| POST | `/api/portforwards` | 建转发 | 是 | 见 4.5 | `201`，转发对象 |
| DELETE | `/api/portforwards/{id}` | 关转发 | 是 | `id` 为转发 ID | `204` |
| GET | `/api/sessions/{id}/logs` | 会话转录列表 | 是 | 无参数 | `200`，`{"logs":[{"name","size","modTime"}]}` |
| GET | `/api/sessions/{id}/logs/{name}` | 下载单份转录 | 是 | `name` 含纳秒时间戳，例如 `20260102-150405.123456789.log` | `200`，`text/plain` 附件；读时脱敏；超 5 MiB 为 `413` |

日志文件在写入时经隐私引擎与 Vault 精确凭据值脱敏；下载时还会对已有文件再次读时脱敏，不提供原文下载。历史文件本身不会因新规则而改写。转发对象只存在于内存，进程重启即消失（`internal/api/advanced_api.go:3`）；本地监听型转发（`local`/`dynamic`）强制绑定回环地址（`internal/ssh/forward.go:81`–`85`）。

### 3.4 终端与 WebSocket

| 方法 | 路径 | 用途 | 登录 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- | --- |
| GET | `/ws` | 终端多路复用 | 是（仅 Cookie） | 无查询参数，升级后按帧协议收发 | `101` 后为文本帧，见第 6 节 |

终端会话 ID **不走查询参数或头部**，而是在升级完成后的 `terminal.open` 帧里携带。

### 3.5 SFTP 与传输

远端文件操作只在 `protocol` 为 `ssh`（或空，等价 SSH）的会话上可用，其他协议返回 `422`（`internal/api/sftp_api.go:86`–`89`）。本地文件操作以 `TERMDECK_LOCAL_ROOT` 为根，同一套操作名。

| 方法 | 路径 | 用途 | 登录 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- | --- |
| GET | `/api/sessions/{id}/sftp/list` | 列目录 | 是 | 查询参数 `path`（默认 `/`） | `200`，`path`、`entries` |
| GET | `/api/sessions/{id}/sftp/read` | 读文本 | 是 | 查询参数 `path` | `200`，`path`、`content`；超 1 MiB 为 `422` |
| GET | `/api/sessions/{id}/sftp/download` | 原生选择器下载 | 是 | `path` 为规范的远端绝对路径，拒绝目录和符号链接 | `200`，`application/octet-stream`，含 `Content-Length`，不提供断点 |
| PUT | `/api/sessions/{id}/sftp/write` | 写文本 | 是 | `path`、`content` | `204` |
| POST | `/api/sessions/{id}/sftp/mkdir` | 建目录 | 是 | `path` | `201` |
| POST | `/api/sessions/{id}/sftp/rename` | 改名 | 是 | `from`、`to`（目标存在则 `409`） | `204` |
| POST | `/api/sessions/{id}/sftp/chmod` | 改权限 | 是 | `path`、`mode`（3–4 位八进制，≤ `0777`） | `204` |
| POST | `/api/sessions/{id}/sftp/delete` | 批量删除 | 是 | `paths`（1–100 项）、`recursive` | `200`，`deleted`、`failed` |
| POST | `/api/sessions/{id}/sftp/copy` | 复制 | 是 | `from`、`to`、`recursive`、`overwrite` | `201`，`{"copied":[{"from","to"}]}` |
| GET/PUT/POST | `/api/local/{op}` | 本地同构操作 | 是 | 同上，`op` ∈ `list`/`read`/`write`/`mkdir`/`rename`/`chmod`/`delete`/`copy` | 同上；本地 `list` 默认 `path=.` |
| POST | `/api/local/upload-plan` | 查询本地根或预览上传清单 | 是 | `sessionId`、`path` | `200`，`root` 或 `items`，见 4.6 |
| POST | `/api/transfers` | 建传输任务 | 是 | 见 4.6 | `202`，`transferId`、`state=queued` |
| POST | `/api/transfers/{id}/pause` | 暂停可续传任务 | 是 | 无请求体 | `200`，任务对象 |
| POST | `/api/transfers/{id}/resume` | 继续已暂停任务 | 是 | 无请求体 | `200`，原任务重新排队 |
| GET | `/api/transfers` | 列传输 | 是 | 可选 `sessionId` | `200`，`{"transfers":[…]}` |
| GET | `/api/transfers/{id}` | 单任务详情 | 是 | `id` 为传输 ID | `200`，任务对象 |
| DELETE | `/api/transfers/{id}` | 取消任务 | 是 | 已结束任务返回 `409` | `200`，`{"state":…}` |
| GET | `/api/transfers/{id}/download` | 取回下载产物 | 是 | 仅 `direction=download` 且 `state=done` | `200`，`application/octet-stream` |
| POST | `/api/transfers/upload?resume={op}` | 分块上传 | 是 | `init`、`chunk`、`pause`、`cancel`，见 4.6 | `200`，分块上传状态 |
| GET | `/api/transfers/upload?resume=list&sessionId={id}` | 查询可恢复的浏览器上传 | 是 | 仅当前身份和会话 | `200`，`{"uploads":[…]}` |

本地文件操作中 `.tmp` 为保留目录，不可通过接口列出或访问（`internal/sftp/local.go:41`、`:77`）。

### 3.6 监控

| 方法 | 路径 | 用途 | 登录 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- | --- |
| GET | `/api/sessions/{id}/metrics` | 资源采样 | 是 | `id` 为会话 ID；仅 SSH 会话 | `200`，直接返回采样对象（无外层包装） |

采样字段见 4.7。缓存 5 秒，键为「会话 ID + 配置修订 + 采集模式」（`internal/monitor/monitor.go:95`–`96`、`:130`）。Windows 后端对回环主机改用本地原生 API 采样，其他情况一律经 SSH 远端采集（`internal/monitor/monitor.go:74`–`77`）；**遥测目标只支持 Linux 与 Windows**，其他系统返回 `status=unavailable`（`internal/monitor/monitor.go:141`–`152`）。

### 3.7 快捷命令与批量下发

| 方法 | 路径 | 用途 | 登录 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- | --- |
| GET | `/api/quick-commands` | 列模板 | 是 | 无参数 | `200`，`{"commands":[…]}` |
| POST | `/api/quick-commands` | 新建模板 | 管理员 | `name`、`command`、`group`、`sortOrder` | `201`，`command` 对象命中时含 `warnings` |
| PUT | `/api/quick-commands/{id}` | 更新模板 | 管理员 | 同上 | `200`，`command` 对象命中时含 `warnings` |
| DELETE | `/api/quick-commands/{id}` | 删除模板 | 管理员 | 无请求体 | `204` |
| POST | `/api/commands/batch` | 批量下发 | 是 | `sessionIds`（≤100、不重复）、`command`（≤4096）、`confirm`（必须 true） | `200`，`{"results":[…]}` |

批量下发只写入**当前用户已打开的终端通道**，不新建连接；没有活动通道时单项 `error` 为 `no_active_terminal`，背压时为 `backpressure`（`internal/api/round6_api.go:182`–`202`）。

快捷命令 POST/PUT 的保存响应为 `{"command":{…,"warnings":[…]}}`；命中时每项包含 `field`、`kind`、`count`，其中字段名为 `command`，不含命中原文。无命中时空数组会省略。保存的命令原文保持不变，审计只记录告警统计。

### 3.8 偏好与备份

| 方法 | 路径 | 用途 | 登录 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- | --- |
| GET | `/api/preferences` | 读本人偏好 | 是 | 无参数 | `200`，`{"preferences":{…}}` |
| PUT | `/api/preferences` | 合并偏好 | 是 | `preferences`（仅白名单键） | `200`，`{"preferences":{…}}` |
| GET | `/api/backup` | 全量备份 | 管理员 | 无参数 | `200`，`version`/`exportedAt`/`sessions`/`quickCommands`/`preferences` |
| POST | `/api/backup/restore` | 恢复 | 管理员 | 备份对象 + `mode`（`merge`/`replace`）+ `confirm` | `200`，`{"restored":{"sessions","quickCommands"}}` |

偏好键为固定白名单，未知键或类型不符返回 `422`（`internal/quickcmd/quickcmd.go:160`–`186`）：

| 键 | 类型 | 约束 |
| --- | --- | --- |
| `copyOnSelect`、`rightClickPaste`、`enhancedDownload`、`closePrompt` | bool | — |
| `terminalFontSize` | number | 整数 12–24 |
| `scrollback` | number | 整数 1000–100000 |
| `lineHeight` | number | 1–3 |
| `logRetentionDays` | number | 整数 0–3650 |
| `theme`、`colorScheme`、`terminalFontFamily`、`terminalType`、`language`、`defaultEncoding` | string | 非空、≤256 字符、不含控制字符 |

`mode=replace` 时缺 `confirm=true` 返回 `422`（`internal/api/round6_api.go:106`–`109`）。恢复会清空受影响的凭据引用并要求重新录入。

### 3.9 审计

| 方法 | 路径 | 用途 | 登录 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- | --- |
| GET | `/api/audit` | 读审计 | 管理员 | 查询参数 `limit`（1–1000，默认 50） | `200`，`{"entries":[{"at","actor","action","target","result"}]}` |

审计条目**只**暴露这五个字段，角色、明细、远端地址在 JSON 中被 `-` 排除（`internal/store/store.go:94`–`103`、`:156`–`170`）。隐私规则新增动作 `privacy.rule.create`、`privacy.rule.update`、`privacy.rule.delete`；其审计明细仅记 `id`、`name`、`kind`、`type`，不记录 `pattern`。配置告警审计只包含字段、类别与数量，不包含原文。

### 3.10 安全与保险库

| 方法 | 路径 | 用途 | 登录 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- | --- |
| GET | `/api/security/vault` | 读保险库状态 | 管理员 | 无参数 | `200`，见 4.8 |
| PUT | `/api/security/vault` | 切换模式 / 生成或关闭恢复码 | 管理员 | `mode`、`currentPassword`、`recovery`（`keep`/`generate`/`off`，缺省 `keep`） | `200`，状态 + 可选 `recoveryCode`/`warning`/`downgradedFrom` |
| POST | `/api/auth/unlock-recovery` | 用恢复码解锁 | 管理员 | `recoveryCode` | `200`，`{"unlocked":true}` |

`recoveryCode` 是唯一一次明文返回恢复码的字段，其余时间不可再读（`internal/api/security_vault.go:150`–`153`）。失败计数与登录限流共用同一个限流器（`internal/api/security_vault.go:176`–`197`）。

### 3.11 隐私规则

以下路由均要求已登录管理员。规则变更会刷新服务端当前使用的规则快照；规则正文应按敏感配置对待。

| 方法 | 路径 | 用途 | 登录 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- | --- |
| GET | `/api/privacy/rules` | 列出规则 | 管理员 | 无参数 | `200`，`{"rules":[…]}` |
| POST | `/api/privacy/rules` | 新建规则 | 管理员 | 规则字段，见下 | `201`，`{"rule":{…}}` |
| PUT | `/api/privacy/rules/{id}` | 更新规则 | 管理员 | 规则字段，`id` 为规则 ID | `200`，`{"rule":{…}}` |
| DELETE | `/api/privacy/rules/{id}` | 删除规则 | 管理员 | `id` 为规则 ID | `204` |

规则对象字段：`id`、`name`、`kind`、`type`、`pattern`、`caseInsensitive`、`wholeWord`、`action`、`enabled`、`sortOrder`、`createdAt`、`updatedAt`。写请求使用除 `id`、`createdAt`、`updatedAt` 外的字段。`type` 为 `word`/`prefix`/`regex`；`action` 为 `mask`/`warn`/`allow`/`block`。最多 32 条；`prefix` 长度为 3–64，匹配尾部至少 8 位；`regex` 最长 300 字符，必须可编译且不可匹配空串；`word` 至少 2 个字符。无效输入返回 `422 invalid`，不存在的规则返回 `404 not_found`。

---

## 4. 关键请求与响应体

字段名与代码里的 JSON tag 逐字一致。`?` 表示可选。

### 4.1 会话对象（`session.Session`）

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `protocol` | string | `ssh`（默认）/`telnet`/`serial`/`local`；缺省按 `ssh` 处理 |
| `id` | string | 服务端生成 |
| `name` | string | 必填 |
| `host` / `port` / `user` | string/number/string | `ssh` 三者都要；`telnet` 只要 `host`+`port`；`serial`、`local` 的这三项会被归一化为空 |
| `authType` | string | `password`/`privatekey`/`interactive` |
| `options` | object | 协议与高级选项，见 4.2；不允许出现任何含凭据语义的键 |
| `hasPassword` / `hasPrivateKey` / `hasPassphrase` / `hasProxyPassword` / `hasJumpPassword` | bool | 只读的存在性标记 |
| `group` / `color` / `remark` / `encoding` / `sortOrder` / `agentAllowed` | — | 分组、颜色、备注、编码（默认 `utf-8`）、排序、Agent 是否可用 |
| `createdAt` / `updatedAt` / `lastConnectedAt` | string/null | 时间为字符串时间戳；`lastConnectedAt` 可为 `null` |

凭据只写不读：请求可带 `credential`，响应永不回传明文（`internal/session/sqlite.go:19`–`30`）。

### 4.2 `options` 中的高级字段

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `x11` | bool | 开启 X11 转发 |
| `proxy` | object | `{type,host,port,username,enabled}`，`type` 仅 `socks5`/`http` |
| `jump` | object | `{host,port,username}`，`port` 缺省 22 |
| `loginScript` | string | 登录后自动发送的命令行，≤65536 字符 |
| `loginScriptDelayMs` | number | 0–10000，缺省 300 |
| `logTranscript` | bool | 是否落盘会话转录 |

`proxy.password`、`jump.password`、`jump.privateKey` 会被搬进保险库，**不保留**在 `options` 中（`internal/session/advanced.go:111`–`130`）。未知嵌套键一律 `422`。

### 4.3 会话导入 / 备份对象

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `version` | number | 目前只接受 `1` |
| `exportedAt` | string | 导出时间，仅备份/导出返回 |
| `sessions` | array | 会话数组；出现 `credential`/`password`/`privateKey` 等键的条目会被跳过 |
| `quickCommands` | array | 仅备份 |
| `preferences` | object | 仅备份 |
| `mode` | string | 仅恢复：`merge`/`replace` |
| `confirm` | bool | 仅恢复：`replace` 必填 `true` |

导入返回 `created`、`updated`、`skipped`（被跳过条目数组）、`errors`（`[{index,message}]`）。单条失败不影响其他条目。

### 4.4 连接测试 `POST /api/sessions/test`

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `sessionId` | string? | 给定时先用已存配置填充空缺字段并复用其凭据 |
| `protocol` | string? | `ssh`/`telnet`/`serial`/`local` |
| `host` / `port` / `user` | — | 覆盖值 |
| `authType` | string? | 覆盖值 |
| `credential` | object? | 仅本次测试使用，不落库 |
| `options` | object? | 覆盖值 |

响应恒为 `200`：成功 `{"ok":true,"fingerprint":"…","keyType":"…"}`；失败 `{"ok":false,"error":{"code","message"}}`。**不要再按 HTTP 状态码判断连接结果**（`internal/api/knownhosts_api.go:116`–`118`、`:208`–`217`）。

### 4.5 端口转发对象

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `id` | string | 运行时 ID |
| `sessionId` | string | 承载转发的 SSH 会话 |
| `type` | string | `local`/`remote`/`dynamic` |
| `listenHost` / `listenPort` | string/number | 监听地址；`local`、`dynamic` 必须是回环；`0` 表示由系统分配 |
| `targetHost` / `targetPort` | string/number | 目标地址；`dynamic` 忽略 |
| `remoteHost` / `remotePort` / `localHost` / `localPort` | — | `remote` 类型的显式端点，省略时缺省 `127.0.0.1` |
| `socksUsername` / `socksPassword` | string | 仅 `dynamic`，两者必须同时给或同时不给 |
| `state` | string | 建立成功后为 `listening` |

### 4.6 传输请求与任务

#### 参数化操作预览

`POST /api/local/upload-plan` 接收 JSON `{"sessionId":"…","path":"releases"}`。接口先检查当前身份对 SSH 会话的访问权限，再只读遍历引擎本地根目录。它不创建远端目录，也不提交传输任务。

- 空 `path` 返回 `{"root":"…"}`。管理员可见绝对路径，其他获准访问的身份看到 `.`。
- 非空 `path` 可以是根内绝对路径或相对本地根的路径。普通文件生成一项，子目录按父目录在先的顺序递归列出，保留顶层目录名和空目录。
- `items` 中每项有 `localPath`（根内相对路径）、`relative`（相对远端目标目录的路径）、`directory`（布尔值）、`size`（字节数，目录为零）。例如输入 `releases/linux.iso` 时 `relative` 为 `linux.iso`，输入 `releases` 时子文件的 `relative` 为 `releases/linux.iso`。
- 拒绝整个本地根、越界、`..`、UNC 路径、保留的 `.tmp`、符号链接与特殊文件。最多 10,000 项，所选项深度为 0，最深 64，根内相对路径最长 4096 字节。超出清单限制返回 `422`。

界面预览时只列出前 100 项，统计覆盖全部条目。用户再次确认后，前端核对目标并创建缺少的目录，然后按文件调用 `POST /api/transfers`。创建目录和传输文件分别鉴权，发生冲突时不会回滚已建目录。

#### 引擎本地根与远端之间的传输

`POST /api/transfers` 的 JSON 请求包含 `sessionId`、`direction`（`upload`/`download`）、`localPath`、`remotePath`、`overwrite`。`localPath` 相对 `TERMDECK_LOCAL_ROOT`，下载时省略则取远端文件名。

任务对象包含 `transferId`、`sessionId`、`direction`、`localPath`、`remotePath`、`doneBytes`、`totalBytes`、`state`、`error`、`createdAt`、`updatedAt`，可选字段 `resumable` 表示支持暂停和继续。状态为 `queued`、`running`、`paused`、`done`、`failed` 或 `canceled`。此类任务由传输管理器执行，每会话 2 个并发槽，全局最多保留 1000 条任务记录。达到上限时回收最旧的已结束记录。暂停的可续传记录独立限制为最多 256 条，闲置 24 小时后自动清理记录与可访问的暂存文件；暂停过多时返回 `429`，不会占满全局任务上限。

`overwrite=false` 的双栏上传、下载支持断点续传。对 `queued` 或 `running` 任务调用 `POST /api/transfers/{id}/pause` 保留暂存文件。对 `paused` 任务调用 `POST /api/transfers/{id}/resume`，引擎重新检查访问权限和会话配置，沿用原 `transferId` 和进度重新排队。状态不允许或配置已变更时返回 `409`。恢复时完整重读并校验源文件和暂存文件的已确认部分。顺序传输校验连续前缀，并行下载校验所有已完成分块。引擎重启后断点失效，启动和首次向远端目录上传时会清理可识别的旧暂存文件。

#### 浏览器分块上传

网页选择文件或拖入文件时使用 `/api/transfers/upload?resume=…`。这一组接口使用 `uploadId` 和每次请求的确认偏移量，独立于 `GET /api/transfers` 中的任务。

| 方法与 `resume` 值 | 参数与行为 |
| --- | --- |
| `POST init` | JSON 传入 `sessionId`、`remotePath`（含文件名）、`clientUploadId`（UUID）、`size`（非负字节数）和 `fingerprint`（64 位小写十六进制字符串）。恢复时可附原 `uploadId`。同一身份重复提交相同的 `clientUploadId` 可找回已确认位置 |
| `POST chunk` | 查询参数 `uploadId`、`offset`。请求体为原始文件字节，长度必须等于 `min(4 MiB, size - offset)`。零字节文件也需在位置 0 发送一次空块。按顺序提交，最后一块成功后状态为 `done` |
| `POST pause` | 查询参数 `uploadId`，保留暂存和确认位置。继续时以原元数据再次调用 `init` |
| `POST cancel` | 查询参数 `uploadId`，丢弃暂存和断点 |
| `GET list` | 查询参数 `sessionId`，返回 `uploads` 数组，列出当前身份、该会话且断点未过期的暂存任务，包括会话被编辑后等待取消的任务 |

成功响应为 `200`，单项包含初始化元数据以及 `uploadId`、`state`、`offset`（下一个待写字节的位置）、`prefixDigest`。客户端以确认位置为准。分块状态或偏移冲突时返回 `409`，应重新初始化核对位置。初始化和写块共用 8 个处理槽，繁忙时返回 `429`。断点闲置 24 小时后过期，无法跨引擎重启恢复。会话被编辑后不能再续传或新写块；`pause` 和 `cancel` 仍可清理任务，`cancel` 只使用旧连接，不会用修改后的会话配置连接新主机。

网页计算 `fingerprint` 时，依次拼接文件开头和结尾各最多 1 MiB 的字节及 UTF-8 文本 `大小:最后修改时间`（字节、Unix 毫秒），取 SHA-256 的小写十六进制值。重新选文件时还会比较 `prefixDigest`，即按顺序拼接已确认分块的 SHA-256 原始摘要后再次计算 SHA-256 的小写十六进制值。

旧式单次 multipart 上传接口已经取消：对 `/api/transfers/upload` 不带 `?resume` 的请求返回 `404`。当前网页、客户端和脚本统一使用上表的分块协议；它没有恢复 64 MiB 或其它固定总大小上限，每次请求以最多 4 MiB 的有界分块写入。

### 4.7 监控采样

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `cpuPercent` | number/null | 采集失败为 `null` |
| `memUsedBytes` / `memTotalBytes` | number/null | 同上 |
| `disks` | array | `[{mount,usedBytes,totalBytes}]` |
| `netRxBps` / `netTxBps` | number/null | 字节/秒 |
| `uptimeSeconds` / `load1` | number/null | 后者仅 Linux 目标有值 |
| `collectedAt` | string | RFC3339Nano |
| `status` | string | `ok`（六项全成）/`partial`（部分成功）/`unavailable` |
| `errors` | array | 失败项标签，可能含 `来源：loopback-local` |

### 4.8 保险库状态

`mode`（`convenience`/`standard`/`strict`）、`supportedModes`、`dpapiAvailable`、`recoveryEnabled`、`generation`、`locked`、`reason`、`recoveryUnlocked`（`internal/vault/modes.go:61`–`70`）。`strict` 模式在非 Windows 或 DPAPI 不可用时会被拒绝（`422 dpapi_unsupported`）。

### 4.9 登录请求与响应示例

请求（`POST /api/auth/login`，白名单，无需登录态）：

```json
{
  "username": "admin",
  "password": "example-password-1234"
}
```

成功响应 `200`，同时通过 `Set-Cookie` 下发 `termdeck_session`：

```json
{
  "user": {
    "id": "3f8a1c0d9b7e4a52c1d0e9f8a7b6c5d4",
    "username": "admin",
    "role": "admin",
    "agentScoped": false
  }
}
```

失败响应 `401`：

```json
{"error": {"code": "invalid", "message": "用户名或口令错误"}}
```

所有 `id`（用户、会话、转发、传输）都是 16 字节随机数的 32 位小写十六进制表示（`internal/store/store.go:85`–`91`），示例值不代表具体某个对象。

---

## 5. `GET /api/health` 与 `GET /api/version` 响应示例

### 5.1 `/api/health`

字段来自 `internal/api/server.go:181`–`183`。

```json
{
  "status": "ok",
  "version": "0.3.0-alpha.4",
  "uptimeSeconds": 3612,
  "loopbackOnly": true
}
```

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `status` | string | 固定 `ok` |
| `version` | string | 与 `/api/version` 相同 |
| `uptimeSeconds` | number | 进程启动至今的整秒数 |
| `loopbackOnly` | bool | 监听地址是否为回环；`0.0.0.0:49467` 时为 `false` |

### 5.2 `/api/version`

```json
{
  "version": "0.3.0-alpha.4"
}
```

---

## 6. WebSocket `/ws`

### 6.1 握手

| 项 | 值 |
| --- | --- |
| URL | `ws(s)://<host>/ws`，前端按页面协议自动选择 `ws:`/`wss:`（`web/src/lib/ws.ts:12`–`15`） |
| 鉴权 | 仅 Cookie `termdeck_session`；缺失或无效时**在升级之前**返回 HTTP `401` + 统一错误体 |
| 查询参数 | 无 |
| 会话 ID | 升级后在 `terminal.open` 帧的 `sessionId` 字段给出 |
| Origin 校验 | 使用 gorilla 默认策略：无 `Origin` 或与请求 Host 完全一致才允许（`internal/api/ws_api.go:47`–`48`） |
| 子协议 | 不协商 |

握手阶段的 `401` 是普通 HTTP 响应，浏览器侧表现为连接直接失败；前端会额外探测 `/api/auth/me` 区分「登录失效」与「服务不可用」（`web/src/lib/terminalSocket.ts:98`–`117`）。

### 6.2 帧结构

每帧都是一个 JSON 文本信封（`internal/terminal/protocol.go:33`–`38`）：

```json
{"type":"terminal.data","sessionId":"3f8a1c0d9b7e4a52c1d0e9f8a7b6c5d4","channelId":"tab-1","payload":{"data":"bHMNCg=="}}
```

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `type` | string | 见 6.3 |
| `sessionId` | string? | 会话 ID；`open` 时可只写在 `payload` 里 |
| `channelId` | string? | 通道 ID，前端用标签页 ID；服务端在缺省时生成 `c1`、`c2`… |
| `payload` | object? | 类型相关负载 |

硬性约束：

- 单帧上限 1 MiB（`MaxMessageSize`），`conn.SetReadLimit` 与编解码双向都检查（`internal/terminal/protocol.go:30`、`internal/api/ws_api.go:132`）。
- 只接受**文本帧**；收到二进制帧立即关闭连接（`internal/api/ws_api.go:139`–`141`）。
- `payload` 必须是对象，不能是数组或空；`channelId`、`sessionId` 若出现必须是字符串（`web/src/lib/ws.ts:34`–`39`）。

### 6.3 帧类型

| `type` | 方向 | `payload` | 说明 |
| --- | --- | --- | --- |
| `terminal.open` | C→S | `{sessionId,cols,rows}` | 开通道；`cols`/`rows` 缺省 120/30，取值 1–1000 |
| `terminal.data` | 双向 | `{data}` | base64 的 UTF-8 字节；输出按 32 KiB 分片 |
| `terminal.resize` | C→S | `{cols,rows}` | 改变 PTY 尺寸 |
| `terminal.close` | C→S | `{}` | 关闭该通道 |
| `terminal.state` | S→C | `{state}` | `connecting` / `connected` / `disconnected` |
| `terminal.error` | S→C | `{code,message,…}` | 复用 SSH 错误对象；参数非法时为 `{code:"invalid",message:"终端消息无效"}` |
| `terminal.exit` | S→C | `{code,reason}` | 远端退出；异常断开时 `code=-1`，正常为退出码 |
| `terminal.ping` | C→S | `{t}` | 心跳，`t` 为毫秒数 |
| `terminal.pong` | S→C | `{t}` | 原样回显 `t` |
| `transfer.progress` | S→C | 传输任务对象 | 全局广播，`channelId` 为空 |

每个连接最多 64 个通道，通道 ID 与长度上限 256 字符；尺寸不合法或 ID 重复返回 `terminal.error`（`internal/api/ws_api.go:154`–`179`、`internal/terminal/terminal.go:149`–`162`）。

### 6.4 终端尺寸与 resize

1. 打开时用 `terminal.open` 的 `cols`/`rows` 创建 PTY（SSH 侧 `RequestPty("xterm-256color", rows, cols, …)`，`internal/terminal/terminal.go:132`）。
2. 服务端回 `terminal.state=connected` 后，前端会主动再发一次 `terminal.resize` 对齐实际渲染尺寸（`web/src/lib/terminalSocket.ts:213`–`219`）。
3. 前端用 `ResizeObserver` + `FitAddon` 跟随容器变化，60 ms 去抖后重算并发送（`web/src/terminal/TerminalView.tsx:144`–`148`）。

### 6.5 心跳与断开

| 行为 | 事实 |
| --- | --- |
| 心跳发起方 | 客户端，每 10 秒一次，对每个通道发 `terminal.ping`（`web/src/lib/terminalSocket.ts:226`–`231`） |
| 服务端心跳 | 只回应 `pong`，不主动发 `ping`（`internal/api/ws_api.go:215`–`224`） |
| 写超时 | 单帧写截止 10 秒，超时即关闭（`internal/api/ws_api.go:122`–`125`） |
| 发送队列 | 每连接 64 条；队列满立即关闭连接，绝不阻塞 SSH 读取（`internal/api/ws_api.go:60`–`78`） |
| 输入背压 | 通道输入队列满时服务端直接关闭整条连接（`internal/api/ws_api.go:193`–`198`） |
| 自动重连 | 前端最多 3 次，退避 500 ms × 2^n；重连成功后对全部通道重发 `terminal.open`（`web/src/lib/terminalSocket.ts:123`–`130`、`:76`–`82`） |
| 登录失效 | 握手失败且 `/api/auth/me` 返回 `401` 时不再重连，跳转登录页（`web/src/lib/terminalSocket.ts:98`–`117`） |
| 服务端关停 | `Server.Close()` 取消上下文，全部连接被主动关闭（`internal/api/ws_api.go:22`–`35`、`:58`–`59`） |

### 6.6 服务端发送顺序

同一连接只有一个写协程，通道消息按产生顺序进入同一队列；单通道输出由该通道独立串行（`internal/api/ws_api.go:115`–`131`）。因此**不保证跨通道的全局顺序**，只保证单通道内有序。

---

## 7. 与配置/兼容性的关系

- 端口、监听地址、数据目录、日志级别等全部来自环境变量，见 [configuration.md](./configuration.md)。
- 哪些协议可用、哪些高级能力尚未验证，见 [compatibility.md](./compatibility.md)。

---

## 8. 变更约定

- 本文随 `api.Version` 一同演进；当前对应 `0.3.0-alpha.4`。
- `code` 字段视为稳定契约，`message` 视为展示文案。
- 新增路由必须同时更新本文与 `internal/api` 下的测试，否则视为契约缺失。
