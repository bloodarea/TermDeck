# TermDeck 配置参考

文档语言：中文

适用版本：**0.3.0-alpha.5**（`internal/api/server.go:30`）

本文覆盖三件事：进程级环境变量、`data/` 目录下每个文件的用途与处置要求、以及监听/反代/首次启动这些部署时真正会踩到的行为。所有条目都能在代码里指认，来源以「文件:行号」标注。

相关文档：[HTTP 与 WebSocket 接口](./http-api.md) · [平台与协议兼容性](./compatibility.md)

---

## 1. 环境变量总表

TermDeck **没有配置文件**，运行参数来自环境变量。通用参数由 `config.Load()` 读取，默认值定义在 `config.Default()`。SFTP 下载连接上限在创建传输管理器时读取，修改后请重启引擎。

| 变量名 | 作用 | 默认值 | 是否必须 | 备注 |
| --- | --- | --- | --- | --- |
| `TERMDECK_LISTEN` | HTTP 监听地址，形如 `host:port` | `127.0.0.1:49467` | 否 | 非回环地址只打印告警，不阻止启动 |
| `TERMDECK_DATA_DIR` | 数据目录；同时把数据库路径改为 `<dir>/termdeck.db` | 未设置（等价于 `data/`） | 否 | 还决定 `vault.key` 与 `initial-admin.txt` 的落点 |
| `TERMDECK_DB` | SQLite 文件路径，优先级高于 `TERMDECK_DATA_DIR` | `data/termdeck.db` | 否 | 目录不存在时以 `0700` 创建 |
| `TERMDECK_WEB` | 前端构建产物目录 | `web/dist` | 否 | 目录内没有 `index.html` 时返回一段 HTML 占位文本 |
| `TERMDECK_LOG_LEVEL` | 日志级别 | `info` | 否 | 只认 `debug`/`info`/`warn`/`error`，其他值按 `info` 处理 |
| `TERMDECK_LOCAL_ROOT` | 服务端本地文件操作根目录 | `data/local` | 否 | 所有 `/api/local/*` 都被限制在此根内，越界与符号链接逃逸一律拒绝 |
| `TERMDECK_SFTP_MAX_CONNECTIONS` | 每个会话用于双栏下载的 SSH 连接上限，含共享主连接 | `16` | 否 | 接受 `1`–`64` 的整数，非法值沿用默认值。设为 `1` 关闭多连接下载。两个并发任务共享额度，每条额外连接都要独立认证 |
| `TERMDECK_ADMIN_USER` | 首次初始化时创建的管理员用户名 | `admin` | 否 | 仅在「用户表为空」的首次启动生效 |
| `TERMDECK_ADMIN_PASSWORD` | 首次初始化时管理员口令 | 未设置则随机生成 | 否 | 仅在首次启动生效；生成值会打印到 stdout 并写入文件 |
| `TERMDECK_X11_DISPLAY` | X11 转发使用的显示地址覆盖值 | 未设置（回退到 `DISPLAY`） | 否 | 只在会话 `options.x11=true` 时才被读取 |
| `TERMDECK_LAUNCH_TOKEN` | 设为 `0`/`off`/`false`/`no` 时关闭便捷模式的启动令牌门禁（`internal/api/launch_token.go`） | 未设置（启用） | 否 | 仅在「便捷模式 + DPAPI 可用 + 保险库已解锁 + 回环监听」时才有门禁可关 |
| `TERMDECK_UPDATE_FEED` | 「检测更新」查询的发布源地址（`GET /api/update/check`） | 未设置（用项目自己的 GitHub Releases 列表） | 否 | 分支或内网部署可指向自己的清单；**只由后端读取**，前端不能传 URL |
| `TERMDECK_NO_BROWSER` | 非空时启动不自动打开浏览器（`cmd/termdeck/main.go` 的 `announce`） | 未设置 | 否 | 开发期反复重启时使用 |
| `TERMDECK_NO_PAUSE` | 非空时启动失败后不等待回车（`fatal`） | 未设置 | 否 | 只影响双击启动时的「按回车关闭」行为 |

**便携发行包的路径规则**：`config.PortableLayout`（`internal/config/portable.go`）在「exe 同级存在 `app/index.html`」时，把 `TERMDECK_DATA_DIR`/`TERMDECK_WEB`/`TERMDECK_LOCAL_ROOT` 的默认值锚定到 exe 所在目录；任何显式设置的环境变量都优先，不会被覆盖。发布包里的启动器还会额外注入这三条路径，因此从任意工作目录双击都不会把数据写到别处。

补充说明：

- `TERMDECK_DATA_DIR` 与 `TERMDECK_DB` 同时设置时，**`TERMDECK_DB` 生效**（后加载覆盖前值，`internal/config/config.go:41`–`49`）。
- `TERMDECK_DATA_DIR` 还会作为「数据目录」直接决定 `vault.key` 的位置（`cmd/termdeck/main.go:47`–`51`）；日志目录则始终是**数据库文件所在目录**下的 `logs/`（`internal/api/advanced_terminal.go:22`）。只设 `TERMDECK_DB` 而不设 `TERMDECK_DATA_DIR` 时，密钥文件跟随数据库目录。
- 所有变量都在读取时 `TrimSpace`，空字符串等价于未设置。
- `*_test.go` 里出现的变量（例如集成测试用的 `TERMDECK_R5_TARGET`）不属于运行配置，未列入本表。

### 1.1 间接影响的系统环境变量

这两个不是 TermDeck 自定义变量，但会影响 X11 转发行为：

| 变量 | 作用 | 默认/回退 | 来源 |
| --- | --- | --- | --- |
| `DISPLAY` | X11 显示地址，例如 `:0` | 空值时按 `:0` 处理 | `internal/ssh/x11.go:136`、`:57`–`62` |
| `XAUTHORITY` | Xauthority 文件路径 | 空值时用 `$HOME/.Xauthority` | `internal/ssh/x11.go:94`–`102` |

找不到匹配 cookie 时不会报错退出，而是要求本机 X server 允许无认证连接（`internal/ssh/x11.go:86`–`88`）。

---

### SFTP 上传与下载

在「设置 → 连接」中，上传和下载默认都勾选「自动」。取消其中一项即可单独调整。设置按用户保存，适用于新建任务，暂停后继续的任务沿用创建时的参数。重新勾选「自动」会保留上次的手动值。

| 方向 | 自动模式 | 手动模式 |
| --- | --- | --- |
| 上传 | 双栏上传按文件大小确定写入窗口，浏览器上传沿用原有分块写入策略 | 写入窗口可选 32–2048 KiB，限制每次 SFTP 写入量，不改变浏览器断点续传的确认单位 |
| 双栏下载 | 根据文件大小和实测吞吐量调整并行连接 | 分块大小可选 32–2048 KiB，目标连接数可选 1–64，含主连接。设为 1 可关闭多连接下载 |

手动下载仍受 `TERMDECK_SFTP_MAX_CONNECTIONS`、同一会话的其他任务及剩余分块数限制。额外连接建立失败时，下载会使用已有连接继续。

## 2. 数据目录

### 2.1 默认布局

以默认配置运行后，`data/` 下会出现：

| 路径 | 产生时机 | 作用 | 处置要求 |
| --- | --- | --- | --- |
| `termdeck.db` | 首次启动 | SQLite 主库：用户、登录态、会话配置、分组、快捷命令、偏好、审计、已知主机密钥 | **禁止提交、禁止外传** |
| `termdeck.db-wal` | 首次写入后 | SQLite WAL 日志，含尚未合并的真实数据 | **禁止提交、禁止外传** |
| `termdeck.db-shm` | 首次写入后 | SQLite 共享内存索引文件 | 禁止提交；单独拷走无意义 |
| `vault.key` | 首次初始化管理员时 | 保险库主密钥的密码包裹文件（含 KDF 参数与盐） | **禁止提交、禁止外传**；丢了等于所有已存凭据不可恢复 |
| `initial-admin.txt` | 仅在自动生成口令时 | 首次管理员用户名与口令，权限 `0600` | **首次登录后立即删除**；禁止提交 |
| `logs/<sessionId>/<YYYYMMDD-HHMMSS.nanoseconds[-序号]>.log` | 会话开启转录时 | 终端输出转录，写入前按隐私规则与当前会话凭据做脱敏 | **禁止提交、禁止外传**；可能含主机名、路径、命令输出 |
| `local/` | 首次文件操作 | `TERMDECK_LOCAL_ROOT` 根目录，权限 `0700` | 按业务数据处置 |
| `local/.tmp/` | 下载开始时 | 本地下载的暂存区，文件名 `<transferId>.part` | 传输中和暂停时请保留，删除会破坏续传 |
| 远端目标目录内的 `.termdeck-<id>.part` | 双栏上传、路径上传或浏览器分块上传时 | 可续传的远端暂存文件，成功后改为目标名 | 暂停时保留。请在队列内取消任务以清理暂存文件 |

### 2.2 关键实现细节

- 数据库目录以 `0700` 创建，连接建立后立即执行 `PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;`（`internal/store/store.go:23`–`35`）。因此备份时**必须**同时处理 `-wal`/`-shm`，或先停进程。
- `vault.key` 以 `O_EXCL` + `0600` 创建，只允许在初始化阶段生成一次；后续解锁失败**不会**覆盖它（`internal/vault/vault.go:109`–`112`、文件头注释）。
- 转录文件名含纳秒时间戳，碰撞时追加序号，并以独占创建避免覆盖；目录名为会话 ID，且只接受匹配 `^[A-Za-z0-9._-]{1,128}\.log$` 的文件名（`internal/transcript/transcript.go:25`、`:93`–`:115`）。单份日志读取上限 5 MiB（`internal/transcript/transcript.go:23`）。
- `.tmp` 是保留目录：既不能被 `/api/local/*` 列出，也不能作为路径访问（`internal/sftp/local.go:41`、`:77`）。

### 2.3 隐私与脱敏

服务端隐私引擎对已识别的凭据格式和 Vault 中精确凭据值执行脱敏，覆盖 PEM、URL userinfo、JWT，以及 OpenAI、GitHub/GitLab、npm/PyPI、Hugging Face、Google、AWS、阿里云、腾讯云、Slack、Stripe、SendGrid、Mailgun 等常见令牌或密钥格式，也识别 Bearer/Basic、URL 查询参数及赋值式。PII 默认策略为：邮箱、手机号、通过校验位的身份证号与通过 Luhn 校验的银行卡号进行遮挡；中文人名仅告警，不改写。`***` 表示对应内容被替换，不是原值的一部分。自动识别旨在降低意外泄漏风险，不代表能识别所有任意文本中的秘密。

可由管理员通过 `GET/POST /api/privacy/rules` 与 `PUT/DELETE /api/privacy/rules/{id}` 管理自定义规则，详见 [HTTP 接口参考](./http-api.md)。规则类型为 `word`、`prefix`、`regex`，动作支持 `mask`、`warn`、`allow`、`block`，总数最多 32 条；prefix 长度 3–64 且匹配尾部至少 8 位，regex 最长 300 字符且必须可编译、不可匹配空串。规则应用于服务端扫描链路；它不是界面隐藏机制。

界面层不隐藏敏感值，**安全边界在服务端处理与持久化层**。日志下载时会重新脱敏，但已有日志文件不会被原地改写；日志文件名、权限（`0600`）、路径隔离与单文件 5 MiB 限制保持不变。配置导出与全量备份会包含登录脚本、备注与快捷命令等用户保存的原文（也可能含手写凭据），但不包含 Vault 密文；不要把可执行配置当保险库使用，凭据请存入保险库，并妥善保护导出文件。

### 2.4 绝不能入库的东西

仓库 `.gitignore` 已经覆盖 `/data/`、`*.db`、`*.db-wal`、`*.db-shm`、`*.log`、`*.key`、`.env`、`*.pem`。即使如此，仍请注意：

1. 不要把 `data/` 整体打包发给他人——`vault.key` + `termdeck.db` 组合起来就是全部凭据。
2. `logs/` 下的转录是**终端原文**（已按凭据脱敏），仍可能包含内部主机名、目录结构与业务输出。
3. `initial-admin.txt` 一旦泄露等于泄露管理员口令；它只在自动生成口令时出现，不是长期文件。

---

## 3. 监听与端口

| 项 | 值 | 来源 |
| --- | --- | --- |
| 默认监听 | `127.0.0.1:49467` | `internal/config/config.go:30` |
| HTTP 服务超时 | `ReadHeaderTimeout=10s`、`IdleTimeout=120s` | `cmd/termdeck/main.go:86`–`91` |
| 优雅退出 | 收到 `SIGINT`/`SIGTERM` 后最多等 10 秒 | `cmd/termdeck/main.go:101`–`110` |
| 回环判定 | `localhost` 或 `net.IP.IsLoopback()`；主机名为空（如 `:49467`）判为**非回环** | `internal/config/config.go:72`–`82` |

### 3.1 默认只监听本机的理由

TermDeck 把浏览器当唯一客户端，而浏览器与后端同机时不需要暴露端口。代码把「只绑回环」写进了包的雷点注释：所有可配置项必须有安全默认值，监听地址默认只绑回环，避免误暴露到局域网（`internal/config/config.go:3`）。配合仓库 `.gitignore` 对运行期数据的整体排除，默认配置的预期使用方式是单机自用。

### 3.2 非回环时的行为

启动时若 `IsLoopback()` 为假，只打印一条告警日志，然后**照常启动**（`cmd/termdeck/main.go:32`–`34`）：

```
level=WARN msg="监听地址不是回环，若为公网部署请务必启用 HTTPS" listen=0.0.0.0:49467
```

没有任何强制拦截、没有自动 TLS、没有 IP 白名单。绑定 `0.0.0.0` 之后，能访问该端口的人就能看到登录页并尝试登录；是否安全完全取决于你自己加的那层 TLS 与网络隔离。

`GET /api/health` 的 `loopbackOnly` 字段可以用于部署自检（`internal/api/server.go:181`–`183`）。

### 3.3 端口冲突

端口被占用时 `ListenAndServe` 返回错误，进程以退出码 `1` 结束（`cmd/termdeck/main.go:95`–`98`），日志中只有 `HTTP 服务异常退出` 与错误对象，不会自动改端口。

---

## 4. 反向代理与 HTTPS

### 4.1 代码当前**不**处理转发头

全仓库没有任何地方读取 `X-Forwarded-For`、`X-Real-IP`、`Forwarded`。这带来三个可预期后果：

| 机制 | 实际取值 | 后果 |
| --- | --- | --- |
| 登录限流键中的 IP | `r.RemoteAddr` 的主机部分 | 经过反代后所有请求都来自反代地址，**全站共用一个失败计数桶**，5 次失败即对所有人锁 60 秒 |
| 审计入库的远端地址 | `r.RemoteAddr` | 数据库里记的是反代地址，不是真实客户端（该列不经 API 暴露） |
| Cookie 的 `Secure` 标志 | `r.TLS != nil` | TLS 在反代终止时后端看到的是明文 HTTP，**Cookie 不带 `Secure`** |

来源：`internal/api/login_limiter.go:1`（文件头注释明确「never client-supplied forwarded headers」）、`:26`–`35`；`internal/api/auth_api.go:76`；`internal/api/auth_api.go:3`。

### 4.2 因此，反代部署时应当

1. **由反代终止 TLS，并把后端只用回环暴露**（后端仍监听 `127.0.0.1:49467`）。这样外部无法绕过反代直连后端；但限流键与审计里的地址仍只是反代的回环地址，「全站共用失败计数桶」这一点不会改变。
2. 若必须让后端监听非回环，就必须由你保证网络层只允许反代访问该端口。
3. 反代需支持 WebSocket 升级（`/ws` 长连接），并按需放大读超时；后端自身对单帧写只给 10 秒（`internal/api/ws_api.go:122`）。
4. 反代的 Host 必须与浏览器请求一致，否则 `/ws` 的 Origin 校验会拒绝升级（gorilla 默认策略：无 `Origin` 或与请求 Host 完全一致，`internal/api/ws_api.go:47`–`48`）。
5. 不要把「已经上了 HTTPS」当成登录限流可靠的替代：限流桶仍然是按反代 IP 共享的。

### 4.3 关于 Cookie 作用域

Cookie 固定 `Path=/`、`HttpOnly`、`SameSite=Lax`，没有 `Domain` 设置（`internal/api/auth_api.go:76`）。挂在子路径下的反代（例如 `https://host/termdeck/`）不会工作，因为前端请求的是根路径 `/api/...`（`web/src/lib/api.ts:108`–`110`）且后端路由也按根路径匹配。

---

## 5. 首次启动初始化流程

`main()` 的启动顺序（`cmd/termdeck/main.go:28`–`68`）：

1. 读取 `TERMDECK_LOG_LEVEL` 构造 `slog` 文本日志，输出到 stdout（`cmd/termdeck/main.go:163`–`176`）。
2. 读取完整配置；非回环则告警。
3. 打开/创建 SQLite（目录 `0700`，启用 WAL）。
4. **作废全部历史登录态**（`InvalidateAllAuthSessions`）。失败则拒绝启动。
5. 计算数据目录，创建 `FileVault(<dataDir>/vault.key)`，此时保险库处于**锁定**状态。
6. `initializeAdmin`：仅当用户表为空时执行。
7. 装配会话仓库、API、保险库策略、本地文件根，启动清理协程（每分钟清理过期登录态）。
8. 监听端口，等待退出信号。

### 5.1 `initializeAdmin` 的真实逻辑

`cmd/termdeck/main.go:114`–`160`，逐条对应：

| 步骤 | 行为 |
| --- | --- |
| 1 | `CountUsers()`；返回错误或用户数 > 0 时直接返回，**不做任何事** |
| 2 | 用户名取 `TERMDECK_ADMIN_USER`，为空则 `admin` |
| 3 | 口令取 `TERMDECK_ADMIN_PASSWORD`；为空则视为「生成模式」 |
| 4 | 生成模式：取 15 字节密码学随机数，用 `base64.RawURLEncoding` 编码成 20 字符口令 |
| 5 | `vault.Initialize(password)` 生成主密钥并用该口令包裹，写入 `vault.key`（`0600`） |
| 6 | 生成模式下额外把 `username`/`password` 写入 `<dataDir>/initial-admin.txt`（`O_EXCL`、`0600`），**并**打印到 stdout |
| 7 | `CreateUser(username, password, "admin", false)` 落库 |

由此可得几个实际结论：

- 只要用户表非空，`TERMDECK_ADMIN_USER` / `TERMDECK_ADMIN_PASSWORD` **完全不再生效**，改这两个变量不会改已有口令。
- `initial-admin.txt` 用 `O_EXCL` 创建：如果文件已存在，初始化会**失败并拒绝启动**（错误被 `main` 记为「管理员初始化失败」）。清空 `data/` 后重试，或手工删除该文件。
- 明文口令只出现在两处：stdout 与 `initial-admin.txt`；结构化日志里刻意不记录（`cmd/termdeck/main.go:155`–`158`）。
- `GET /api/auth/me` 的 `defaultPassword` 表示「当前口令是否仍等于代码里内置的初始口令」。由于默认走随机生成，绝大多数部署从一开始就是 `false`；它只在你把口令显式设成那个内置值时才是 `true`。
- 改口令要求新口令 12–128 字符、不能与旧口令相同、也不能等于内置初始口令（`internal/auth/auth.go:98`、`:119`–`122`）。

### 5.2 启动后保险库为何是锁的

进程启动时不持有解锁口令，`vault.key` 只能由登录时的口令解开：管理员登录成功后会用同一口令尝试解锁保险库（`internal/auth/auth.go:168`–`172`）。因此在**重启后第一次登录之前**，任何需要解密凭据的操作都会得到 `423 vault_locked`。这是刻意设计：不静默降级为明文，也不缓存口令。

### 5.3 重置管理员

代码没有提供「忘记口令」后门。可选路径只有：

1. 用另一名管理员账号登录并改密；
2. 删除 `vault.key` 与数据库中的用户/凭据数据后重新初始化（等同于重建部署，已存凭据全部作废）；
3. 若启用了恢复码，用 `POST /api/auth/unlock-recovery` 先解锁保险库。

---

## 6. 配置自检清单

| 检查 | 期望 |
| --- | --- |
| `GET /api/health` 的 `loopbackOnly` | 单机自用应为 `true` |
| `GET /api/health` 的 `version` | 与所部署版本一致 |
| 启动日志首行 | `TermDeck 后端启动`，含 `listen`、`version`、`webDist` |
| `data/` 权限 | 仅服务账号可读（`0700`） |
| `initial-admin.txt` | 首次登录后已删除 |
| 反代场景 | 后端仍绑回环；`/ws` 可升级；Host 与浏览器一致 |
| 日志级别 | 生产建议 `info`；`debug` 不改变脱敏行为 |
