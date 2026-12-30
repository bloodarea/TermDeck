# TermDeck 开发指南

> **文档语言：中文**
> 适用版本：0.3.0-alpha.5
> 面向读者：第一次把本仓库跑起来、准备提 PR 的贡献者。命令全部来自仓库里的 `scripts/*.ps1`、`go.mod`、`web/package.json`，没有写仓库里不存在的脚本。

---

## 1. 环境要求

| 项 | 要求 | 依据 |
| --- | --- | --- |
| 操作系统 | Windows 10/11 为主目标；Linux/macOS 可构建、可跑后端与前端，但**本地终端不可用** | `internal/localterm/local_other.go` 在非 Windows 直接返回 `local terminal unsupported: Windows ConPTY is required` |
| Go | 1.27.3 | `go.mod` 的 `go 1.27.3` |
| Node.js | `^20.19.0 || >=22.12.0` | `web/node_modules/vite/package.json` 的 `engines`（Vite 8 的要求） |
| npm | 随 Node 提供（本机验证为 11.19.1） | `web/package.json` |
| PowerShell | Windows PowerShell 5.1 或更高 | 四个 `.ps1` 用到 `Join-Path`、`Start-Process`、`Compress-Archive` |
| C 编译器 | **不需要** | SQLite 用 `modernc.org/sqlite`（纯 Go），`go.mod` 里无 cgo 依赖 |
| 本地终端能力 | 依赖 ConPTY | `internal/localterm/local_windows.go` 调 `conpty.IsConPtyAvailable()`，不可用时报错而不是降级。最低 Windows 版本未在仓库中声明，**待确认** |

前端与后端各有独立的依赖树：Go 依赖由 `go.mod`/`go.sum` 管，Node 依赖在 `web/package.json`。仓库根目录没有 `package.json`。

---

## 2. 从零启动

### 2.1 安装依赖

```bash
# 仓库根
go mod download

# 前端依赖
cd web
npm install
cd ..
```

### 2.2 路径 A：一条命令起开发环境（推荐）

```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\dev.ps1
```

`scripts/dev.ps1` 做两件事：

1. 在**最小化窗口**里以仓库根为工作目录启动 `go run ./cmd/termdeck`（后端，监听 `127.0.0.1:49467`）。
2. 切到 `web/`，若 `node_modules` 不存在先 `npm install`，然后 `npm run dev` 起 Vite dev server（默认 5173），把 `/api` 和 `/ws` 代理到 `http://127.0.0.1:49467`。

浏览器打开 Vite 打印的地址（默认 <http://localhost:5173/>）。开发期前端走 Vite，后端不需要 `web/dist`。

### 2.3 路径 B：手动两个终端

```bash
# 终端 1（仓库根）：后端
go run ./cmd/termdeck

# 终端 2：前端
cd web
npm install      # 仅首次
npm run dev
```

等价，只是拆成两个窗口、后端日志直接可见。**工作目录必须是仓库根**：`web/dist`、`data/` 都是相对进程工作目录解析的（`internal/config/config.go` 的 `Default()`）。

若只想验证后端而不起前端：

```bash
go run ./cmd/termdeck
curl http://127.0.0.1:49467/api/health
```

`/api/health` 与 `/api/version` 不需要登录，返回 `status`、`version`、`uptimeSeconds`、`loopbackOnly`。

### 2.4 默认地址与首次登录

| 项 | 值 | 来源 |
| --- | --- | --- |
| 后端监听 | `127.0.0.1:49467` | `config.Default().Listen`，可用 `TERMDECK_LISTEN` 覆盖 |
| 前端 dev | `5173`（Vite 默认端口，`vite.config.ts` 显式设置） | `web/vite.config.ts` |
| 生产前端 | 由 Go 托管 `web/dist` | `internal/api/server.go` 的 `staticHandler` |
| 管理员用户名 | `admin` | `cmd/termdeck/main.go`，`TERMDECK_ADMIN_USER` 可覆盖 |
| 管理员口令 | `TERMDECK_ADMIN_PASSWORD` 指定值；未设置时随机生成并写入 `data/initial-admin.txt` | `cmd/termdeck/main.go` |

首次启动（`users` 表为空）时 `initializeAdmin` 的行为：

- 读 `TERMDECK_ADMIN_USER`（默认 `admin`）与 `TERMDECK_ADMIN_PASSWORD`。
- 若 `TERMDECK_ADMIN_PASSWORD` 为空，则生成 15 字节随机口令（base64url），写入 `<数据目录>/initial-admin.txt`（权限 0600），并且**只打印到标准输出**，不进结构化日志。
- 创建管理员后立即用该口令初始化保险库密钥文件。
- 后续启动只要已存在用户就跳过这一步，环境变量不再生效（改口令走界面里的「修改口令」）。

口令相关约束（`internal/auth`）：

- 改口令要求新口令 12–128 字符，且不能与旧口令相同；策略函数里不持有任何具体口令字面量。
- 是否「仍用初始口令」只看库里的 `users.password_custom` 标记：`GET /api/auth/me` 返回 `defaultPassword: !passwordConfigured`，前端据此提示尽快修改。
- 「仍然用初始口令」的右上角常驻提示**每个实例只提醒一次**：`/api/auth/me` 额外返回实例级标记 `passwordNotice`，前端渲染提示的同时 `POST /api/auth/password-notice` 确认；该标记只在引擎内存里，刷新页面 / 重开标签页都不再弹，进程重启后再提醒一次（不要把它做成 localStorage 永久记忆，否则换实例也不再提示）。
- 每次进程重启都会作废全部登录态（`store.InvalidateAllAuthSessions`），刷新页面也要重新登录。

### 2.5 开发期常改的环境变量

| 变量 | 作用 |
| --- | --- |
| `TERMDECK_LISTEN` | 监听地址，如 `127.0.0.1:8080` |
| `TERMDECK_DATA_DIR` | 数据目录（决定 `termdeck.db`、`vault.key`、`logs/` 的位置） |
| `TERMDECK_DB` | 直接指定 SQLite 文件路径 |
| `TERMDECK_WEB` | 前端产物目录（默认 `web/dist`） |
| `TERMDECK_LOCAL_ROOT` | 服务端本地文件根（默认 `data/local`），SFTP 面板左栏就是它 |
| `TERMDECK_LOG_LEVEL` | `debug`/`info`/`warn`/`error` |
| `TERMDECK_ADMIN_USER` / `TERMDECK_ADMIN_PASSWORD` | 仅首次初始化生效 |

改了 `TERMDECK_LISTEN` 就要同步改 `web/vite.config.ts` 里的 `backend` 常量，否则 Vite 代理打不到后端。

---

## 3. 构建与打包

### 3.1 `scripts/build.ps1`

顺序固定：**先前端后后端**。

1. 进 `web/`，`node_modules` 不存在则 `npm install`，然后 `npm run build`（即 `tsc --noEmit && vite build`）。类型检查失败会直接中断，不会产出 `web/dist`。
2. 回仓库根，构建**两个**可执行文件，统一加 `-trimpath -ldflags "-s -w"`（剥符号，体积约降 1/3）：

```powershell
go build -trimpath -ldflags "-s -w" -o bin/TermDeck.exe             ./cmd/launcher
go build -trimpath -ldflags "-s -w" -o bin/core/termdeck-core.exe   ./cmd/termdeck
```

产物：

| 路径 | 角色 | 体积量级 |
| --- | --- | --- |
| `bin/TermDeck.exe` | 启动器：定位引擎与界面、注入路径、等待引擎退出 | ~2 MB |
| `bin/core/termdeck-core.exe` | 引擎：HTTP/WS、SSH/SFTP、存储、保险库 | ~13 MB |
| `web/dist/` | 前端静态产物，发布时拷成 `app/` | ~1 MB |

为什么拆两个：`-s -w` 只能把单体压到 ~14 MB，真正减小分发包要拆**更新单元**。启动器几乎不变、引擎升级时整体替换、界面单独替换，用户快捷方式指向的 `TermDeck.exe` 始终稳定。Go 本身是静态链接、无 cgo，**没有可拆的 DLL**；界面与文档本来就在磁盘上，不在二进制里。

注意：`go build` 不会把前端嵌进二进制，运行时按 `TERMDECK_WEB` 读磁盘。仓库内直接跑 `bin/core/termdeck-core.exe` 时，若工作目录是仓库根，会按默认 `web/dist` 找到前端；在别处运行会看到「前端尚未构建」的提示页——这正是发布包由启动器注入 `TERMDECK_WEB` 的原因。

图标资源：`assets/logo/termdeck.ico` 由 `scripts/gen-icon.py` 生成，通过同目录下的 `rsrc_windows_amd64.syso` 编进二进制，`go build` 会自动带上。**两个可执行文件都要带**：

| 目标 | syso 路径 | 用户看到的位置 |
| --- | --- | --- |
| 启动器 | `cmd/launcher/rsrc_windows_amd64.syso` | 资源管理器 / 桌面快捷方式的图标 |
| 引擎 | `cmd/termdeck/rsrc_windows_amd64.syso` | 控制台窗口左上角图标 |

改图标后两个都要重新生成：

```powershell
go run github.com/akavel/rsrc@v0.10.2 -ico assets/logo/termdeck.ico -o cmd/launcher/rsrc_windows_amd64.syso
go run github.com/akavel/rsrc@v0.10.2 -ico assets/logo/termdeck.ico -o cmd/termdeck/rsrc_windows_amd64.syso
```

漏掉启动器那条是最常见的坑：资源管理器仍然显示系统默认图标。

### 3.2 `scripts/package-alpha.ps1`

1. 先调用 `build.ps1`。
2. 清空并重建 `dist/TermDeck-0.1.0-alpha.3-Windows-x64/`（版本号在脚本里硬编码），按运维使用习惯组装：

```text
TermDeck-<版本>-Windows-x64├── TermDeck.exe          启动器
├── core\                 引擎（独立更新单元）
├── app\                  界面（来自 web/dist）
├── version.json          版本与组件清单，供后续自动更新
├── 先看这里-使用说明.txt   来自 scripts/dist/
├── 文档\                 由 docs/ 生成，截图引用改写为 images/
└── data\                 首次启动由程序创建
```

3. `Compress-Archive` 打成同名 zip。

`dist/`、`bin/`、`web/dist/` 都在 `.gitignore` 里，不要提交。

### 3.3 分发包里没有脚本

发布包**不放** `.ps1` / `.cmd`。双击 `TermDeck.exe` 即启动并自动打开浏览器，路径解析、端口顺延、首次口令提示都由启动器与引擎自己完成（见 `cmd/launcher/main.go`、`cmd/termdeck/main.go`）。

调试用开关：

| 环境变量 | 作用 |
| --- | --- |
| `TERMDECK_NO_BROWSER=1` | 启动不自动打开浏览器（开发时反复重启很有用） |
| `TERMDECK_NO_PAUSE=1` | 启动失败不等待回车 |
| `TERMDECK_LAUNCH_TOKEN=0` | 关闭便捷模式的启动令牌门禁，便于用 curl 直接测接口 |

---

## 4. 测试

### 4.1 命令

```bash
# 后端（仓库根）
go test ./...

# 前端类型检查（web/ 下，tsconfig 已设 noEmit）
cd web
npx tsc --noEmit
```

`npm run build` 里已经包含 `tsc --noEmit`，所以构建通过即类型检查通过。前端**没有**单元测试运行器：`web/package.json` 只有 `dev`/`build`/`preview` 三个脚本，没有 vitest/jest 之类；前端验证靠类型检查 + 手工/浏览器自动化回归。

### 4.2 测试文件分布

`internal/` 与 `cmd/` 下目前共 49 个 `*_test.go`，按包分布：

| 包 | 测试文件数 | 包 | 测试文件数 |
| --- | --- | --- | --- |
| `internal/api` | 12 | `internal/monitor` | 3 |
| `internal/ssh` | 8 | `internal/store` | 3 |
| `internal/session` | 4 | `internal/terminal` | 3 |
| `internal/vault` | 4 | `internal/localterm` | 2 |
| `internal/telnet` | 2 | `internal/transfer` | 2 |
| `internal/auth` | 1 | `internal/config` | 1 |
| `internal/serial` | 1 | `internal/sftp` | 1 |
| `internal/transcript` | 1 | `cmd/termdeck` | 1（`main_test.go`） |

`internal/quickcmd` 与 `internal/transport` 目前**没有测试文件**。新增业务逻辑仍按纪律补齐测试（AGENTS.md「必须做的」第 5 条）。

最近一次完整运行（Windows / go1.27.3）所有包 `ok`；单包耗时最长的是 `internal/api`（约 19 秒）。

### 4.3 哪些测试需要外部服务

大部分测试是纯单元测试（临时目录、注入 fake），但有三个 `*_integration_test.go` 加两个 live 测试会按环境变量决定跳过：

| 测试 | 跳过条件 | 需要什么 |
| --- | --- | --- |
| `internal/api/curl_integration_test.go` | `PATH` 里没有 `curl` 时 `t.Skip("curl unavailable")` | 只需要 `curl` 可执行文件；测试会自己 `go build` 一个临时后端，用随机回环端口 + 临时数据目录跑，不碰你现有的 `data/` |
| `internal/api/round6_curl_integration_test.go` | `TERMDECK_R6_INTEGRATION != "1"` 时跳过 | 同上，另需显式打开开关；用于对着私有联调靶场验收 |
| `internal/api/advanced_curl_integration_test.go` | `TERMDECK_R5_TARGET` 为空时跳过 | 一个目录，里面需有 `endpoints.json`、`password.txt`、`known_hosts` 等真实 SSH/Telnet 靶场素材 |
| `internal/ssh/advanced_integration_test.go` | `TERMDECK_R5_TARGET` 为空时跳过 | 同上 |
| `internal/ssh/forward_live_test.go` | `TERMDECK_R5_TARGET` 为空时跳过 | 同上，额外需要一个 SOCKS5/转发可用的靶场 |

也就是说：`go test ./...` 在本机默认环境下**不会真的连 SSH**，R5/R6 相关用例是 opt-in 的；想跑它们，需要自己准备靶场目录并设 `TERMDECK_R5_TARGET`（或 `TERMDECK_R6_INTEGRATION=1`）。这些靶场的具体内容不在本仓库，属于私有联调资产。

`internal/testsupport/protocol-target/` 下的 Python 靶场（`target.py`、`console.py`、`smoke.py`）是手工联调用的本机资产，不参与 `go test`，且**整体被 `.gitignore` 排除**：开发结束后删掉即可，不要提交。

---

## 5. 本地数据目录

默认工作目录为仓库根时，`data/` 下会生成：

| 路径 | 何时产生 | 内容 |
| --- | --- | --- |
| `data/termdeck.db` | 首次启动 | SQLite 主库：`users`、`auth_sessions`、`sessions`、`vault_items`、`known_hosts`、`quick_commands`、`preferences`、`audit_log` |
| `data/termdeck.db-wal`、`data/termdeck.db-shm` | 首次启动 | WAL 模式（`PRAGMA journal_mode=WAL`）的旁路文件 |
| `data/vault.key` | 首次初始化管理员 | 口令派生 KEK 包裹的主密钥；格式含版本、模式、槽位。旧 v1 数据迁移时会额外留下 `data/vault.key.v1.bak` |
| `data/initial-admin.txt` | 仅当没设 `TERMDECK_ADMIN_PASSWORD` | 自动生成的管理员口令，0600 |
| `data/local/` | 首次初始化文件服务（`sftp.NewLocal`，0700） | SFTP 面板左栏的「服务端本地根」 |
| `data/logs/<sessionId>/*.log` | 会话开启「记录会话日志」后 | 终端输出日志（`logDir()` = 数据目录下的 `logs/`） |

`TERMDECK_DATA_DIR` 会把 `termdeck.db`、`vault.key`、`logs/` 整体搬走（`config.Load()` 里 `DBPath = <dir>/termdeck.db`，`main.go` 里 `dataDir` 也优先取该变量）。`TERMDECK_LOCAL_ROOT` 单独控制本地文件根。

**为什么这些都不入库**：`.gitignore` 明确排除 `/data/`，另外还有全局规则 `*.db`、`*.db-wal`、`*.db-shm`、`*.key`、`*.log`。这些文件里有加密后的 SSH 凭据、主密钥、审计记录和终端日志，属于绝不能进版本库的运行期资产。

---

## 6. 代码约定

### 6.1 文件头注释

每个源文件前几行固定三件套（见 AGENTS.md「三层上下文」）：

1. 第一行写这个文件/包的职责。
2. 第二行写「注意事项：遵循 AGENTS.md > skills/ > 文件头注释」。
3. 之后是该文件的具体雷点（≤5 行），例如「代理目标端口必须与后端 `config.Default` 的 Listen 保持一致，改一处要同步另一处」（`web/vite.config.ts`）。

Go 包注释写在 `package xxx` 之前（`// Package api owns HTTP routing...`），TypeScript/CSS 用同样的中文格式。

### 6.2 `data-testid` 命名

前缀是**区域名**，后接控件语义，全小写连字符；动作按钮另用 `btn-` 前缀。分布最多的几类：`session-*`（101 处）、`sftp-*`（24）、`settings-*`（24）、`serial-*`（19）、`telnet-*`（18）、`port-*`（17）、`status-bar-*`（14）、`batch-*`（14）。

| 例子 | 位置 | 语义 |
| --- | --- | --- |
| `login-form` / `login-username` | `web/src/pages/LoginPage.tsx` | 登录表单与输入框 |
| `status-bar` / `status-bar-text` / `status-bar-indicator` | `web/src/terminal/StatusBar.tsx` | 连接状态区 |
| `pane-toolbar` / `pane-toolbar-transfer` / `pane-toolbar-search` | `web/src/terminal/PaneToolbar.tsx` | 终端面板工具栏 |
| `btn-split-vertical` / `btn-split-horizontal` | 同上 | 分屏按钮（动作类用 `btn-`） |
| `server-info-panel` / `server-info-uptime` | `web/src/terminal/ServerInfoPanel.tsx` | 服务器信息浮层 |
| `sftp-*`、`transfer-*` | `web/src/sftp/` | 文件面板与传输面板 |

规则来源是纪律要求「交互控件必须有稳定 `data-testid`、可读文本、明确状态（连接中/已连接/断开/传输中）」——改动交互时不要删旧 id，也不要让 id 含随机数或索引。

### 6.3 界面文案与状态

- 所有界面文案走 `web/src/lib/i18n.ts` 的 `useT()`，新增文案要在 `dictionary` 里同时给 `zh-CN` 与 `en-US`。中文键兼作缺键回退。
- 连接状态统一用 `connecting` / `connected` / `disconnected`（后端 `terminal.State`，前端 `TerminalState`），传输用 `queued` / `running` / `paused` / `done` / `failed` / `canceled`（`internal/transfer`）。新增状态要同时改前后端与展示。

### 6.4 文档分区与提交纪律

- `docs/` 只写**已实现**功能的说明；需求、方案、验证中/阻塞中的过程材料不进发布区（过程材料目录在 `.gitignore` 里整体排除）。被取代的旧版进同目录 `olds/`。
- 新增或修改业务逻辑必须带测试，无测试不合入。
- 危险操作（删除文件、批量下发命令）必须在 UI 上有确认步骤，并在后端留审计记录。
- 凭证零信任：口令/私钥只经后端保险库加解密，绝不下发明文到浏览器，也不写进日志、错误、审计。

---

## 7. 常见坑

| 坑 | 现象 | 原因与对策 |
| --- | --- | --- |
| 非 Windows 上用「本地终端」 | 打开本地会话立即失败，报 `local terminal unsupported: Windows ConPTY is required` | `internal/localterm/local_other.go` 是显式拒绝，不会用假实现代替；本地终端目前只在 Windows 可用 |
| ConPTY 不可用 | 同上错误，但发生在 Windows 上 | `conpty.IsConPtyAvailable()` 返回 false；换到支持 ConPTY 的系统版本 |
| 只拷走 exe | 浏览器打开是「TermDeck 后端已启动 / 前端尚未构建」 | 静态前端不嵌入二进制，`web/dist` 必须与可执行文件一起、且位于进程工作目录（默认相对路径 `web/dist`）或由 `TERMDECK_WEB` 指过去 |
| 在别处运行刚构建的引擎 | 同上提示页 | 引擎按 `TERMDECK_WEB`（默认 `web/dist`）找前端；从仓库根运行，或用启动器/发布包注入路径 |
| 丢了 `data/vault.key` | 已保存的 SSH 密码/私钥全部无法解密 | 主密钥只存在于该文件里，删除或覆盖等于凭据作废；`strict` 模式且未启用恢复码时换机不可恢复（`convenience`/`standard` 仍可用口令解锁，`v1` 迁移会留 `vault.key.v1.bak`） |
| 保险库锁着 | 相关接口返回 `423 vault_locked` | 需本机解锁（`convenience` 模式启动自动解）或用管理员恢复码；代码里没有退回明文的降级路径 |
| 每次重启都要重新登录 | 刷新/重启后 401 | 启动时 `InvalidateAllAuthSessions` 主动作废全部登录态，登录态 12 小时 TTL |
| 改了后端端口，前端 502/代理失败 | Vite 代理打不到后端 | `web/vite.config.ts` 的 `backend` 与 `config.Default().Listen` 是两处硬编码，必须同步 |
| 上传大文件被拒 | 浏览器提示文件过大或 HTTP `413` | 确认前端资源和引擎均已更新，检查代理的请求体限制。网页发送 `POST /api/transfers/upload?resume=chunk` 时每块最多 4 MiB；旧单次 multipart 入口已移除，不带 `resume` 返回 404 |
| 写大文本被拒 | `422 文件参数无效或文本超过 1MB` | SFTP/本地文本读写上限 `sftp.TextLimit = 1 MiB`；请求体上限 6 MiB + 4 KiB 是给 JSON 转义留的余量 |
| WebSocket 一发大包就断 | 连接被关闭、无错误提示 | 单条终端消息上限 1 MiB（`terminal.MaxMessageSize`），前后端都校验；输入队列满会直接断连而不是丢输入 |
| 监听非回环后仍无 HTTPS | 启动日志 Warn，功能正常但不安全 | 代码只 Warn 不阻止；公网部署需自行在反向代理上做 TLS，Cookie 的 `Secure` 依据实际 TLS 连接判断 |
| 跑了 R5/R6 相关测试却什么都没测 | 输出 `t.Skip(...)` | 需要 `TERMDECK_R5_TARGET` 指向靶场目录，或 `TERMDECK_R6_INTEGRATION=1`；否则这些用例按设计跳过 |
| 提交了 `data/` 或 `dist/` | 被 `.gitignore` 挡下或误提交凭据 | `data/`、`bin/`、`dist/`、`web/dist/`、`node_modules/`、过程材料目录均已排除，不要用 `git add -f` 绕过 |
| 前端构建突然失败 | `tsc --noEmit` 报类型错误 | `npm run build` 先类型检查再打包，`tsconfig.json` 开了 `strict`、`noUnusedLocals`、`noUnusedParameters`、`verbatimModuleSyntax`，未使用的变量也会失败 |

---

## 8. 下一步

- 想理解进程模型、分层、关键数据流与扩展落点：读 [架构概览](architecture.md)。
- 想改前端交互：先看 `web/src/sessions/store.ts` 与 `web/src/lib/terminalSocket.ts`，绝大多数终端行为都由这两处驱动。
