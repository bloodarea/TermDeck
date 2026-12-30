<p align="center">
  <img src="docs/assets/readme-banner.png" alt="TermDeck —— 在浏览器里运行的 SSH 工作台" width="100%">
</p>

<h1 align="center">TermDeck</h1>
<p align="center">在一个浏览器标签里管理服务器：终端、文件管理、主机状态，都在同一处。</p>
<p align="center"><a href="README.md">English</a></p>

<p align="center">
  <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.27-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.27"></a>
  <a href="https://react.dev/"><img src="https://img.shields.io/badge/React-19-61DAFB?style=flat-square&logo=react&logoColor=black" alt="React 19"></a>
  <a href="https://www.typescriptlang.org/"><img src="https://img.shields.io/badge/TypeScript-5.9-3178C6?style=flat-square&logo=typescript&logoColor=white" alt="TypeScript 5.9"></a>
  <a href="https://vite.dev/"><img src="https://img.shields.io/badge/Vite-8-646CFF?style=flat-square&logo=vite&logoColor=white" alt="Vite 8"></a>
  <a href="https://sqlite.org/"><img src="https://img.shields.io/badge/SQLite-3-003B57?style=flat-square&logo=sqlite&logoColor=white" alt="SQLite 3"></a>
  <a href="docs/reference/compatibility.md"><img src="https://img.shields.io/badge/platform-Windows%20x64-0078D4?style=flat-square&logo=windows&logoColor=white" alt="平台：Windows x64"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/bloodarea/TermDeck?style=flat-square" alt="许可证"></a>
  <a href="https://github.com/bloodarea/TermDeck/releases"><img src="https://img.shields.io/github/v/release/bloodarea/TermDeck?style=flat-square&include_prereleases" alt="最新版本"></a>
</p>

## 这是什么

TermDeck 是给运维人员自建的 SSH 工作台。一个小程序跑在你自己的 Windows 机器上，只监听 `127.0.0.1`，把整套界面交给浏览器。终端、双栏文件管理、主机状态、按环境分组的会话和快捷命令，都装在同一个页面里。

被管理的服务器上什么都不用装：所有功能都走一条普通的 SSH 连接，不装额外服务、不开额外端口、不要额外账号。客户端只是一个浏览器，所以换一台能访问到它的电脑，登录后就是同一个工作台。

如果你手上有一批 Linux 机器、NAS、交换机和串口设备，又厌倦了在终端工具、SFTP 程序和一堆主机记录之间来回切换，这个工具就是为此准备的。

## 它解决什么问题

日常运维被切散在好几个工具里：

- 开终端要一个程序，传文件要第二个，做端口转发又要第三个；
- 主机清单只存在某个工具里，换机器时导不干净；
- 一边 `top` 看负载一边改配置文件，还得自己记住哪个窗口是生产环境；
- 密码散落在文本文件或共享表格里，因为客户端保存凭据的方式太别扭。

TermDeck 把这些收在一个登录后面：会话可分组可搜索，凭据在服务端加密保存，传文件是同一个会话的第二个标签页，主机状态直接来自你正在用的那条连接。界面提供深色和浅色两套主题，支持中文和英文。

![TermDeck 主页：侧栏按环境分组的会话列表](docs/assets/screenshots/workspace-home.png)

*会话按环境分组，点一下就能连。*

![TermDeck 里的一条 SSH 终端会话](docs/assets/screenshots/terminal.png)

*真实 SSH 终端，状态栏显示主机负载。*

## 功能

**终端与协议**

- SSH 支持密码、私钥、交互式三种登录方式，可按会话配置代理和跳板机。
- 除 SSH 外还支持 Telnet、串口和 Windows 本地终端，网络设备和串口控制台与服务器共用一个窗口。
- 多标签、横纵分屏；切换标签不会中断正在运行的会话。
- 复制粘贴、回滚区搜索、字体与回滚行数可调，字符编码可按会话设置。

**会话管理**

- 新建、克隆、编辑、排序、搜索会话；按「生产环境」「网络设备」这类分组归档。
- 可选的登录后脚本、备注和颜色标记。
- 会话清单可导出和导入，方便换机；导出的内容不含凭据。
- 工作区数据可整体备份与恢复。

**文件传输**

- SFTP 复用 SSH 会话。左右两栏各有目录树与文件列表，支持按名称过滤、比较同名文件大小和同步浏览。
- 可在浏览器选择文件，或输入引擎本地根目录内的文件或文件夹路径。按路径上传时，先预览单个文件或整棵子目录的清单，确认目标后再上传。
- 底部队列支持暂停和继续上传、下载。浏览器按 4 MiB 分块上传大型镜像。只要引擎未重启，刷新页面后可在断点闲置满 24 小时前重新选择原文件继续上传。

![双栏 SFTP 文件管理：左栏本地目录，右栏远程服务器](docs/assets/screenshots/sftp.png)
*SFTP 复用已经建立的连接，不需要再登录一次。*

**主机状态取自同一条连接**

- CPU、内存、磁盘、网络速率和运行时长，全部通过 SSH 会话采集。
- Linux 主机读 `/proc`，Windows 主机走本机系统接口。
- 数值显示在状态栏和服务器信息面板；采不到就留空，不会编一个数字出来。

**常用操作提速**

- 快捷命令：把反复敲的命令存下来，一键发送到当前终端。
- 批量命令：从列表里勾选若干会话，确认目标后一次下发。它不会替你自动连接，弹窗里也写明了这一点。
- 会话日志落盘，可回看、可下载。

![批量命令弹窗，发送前列出目标会话](docs/assets/screenshots/batch-command.png)

**复杂网络下的连接**

- 每个会话可单独配置 HTTP/SOCKS5 代理和 SSH 跳板机。
- 本地、远程、动态（SOCKS5）三种端口转发随会话保存。
- 本机有 X 服务器时可开 X11 转发；没有 X 服务器时连接照常可用，只是没有图形程序可显示。

**安全**

- 单管理员账号；凭据在服务端加密保存，浏览器拿不到明文。
- 凭据保险库有三种保护模式——便捷模式（本机自动解锁）、标准模式（每次启动输入口令）、严格模式（口令加本机绑定），可选生成一次性恢复码。
- 首次连接某台主机时展示密钥指纹并要求确认；指纹发生变化会被拒绝，直到你手动接受。
- 默认的便捷模式没有登录表单，但访问依然受控：每次启动签发一个新的访问令牌，启动器用它打开浏览器，令牌随即换成 HttpOnly 会话 Cookie 并从地址栏移除。手动打开 `127.0.0.1:49467` 而不带令牌，只会看到一张提示页。
- 登录失败有次数限制，默认只监听本机，服务重启后原有登录态作废。

![首次连接时展示 SSH 主机密钥指纹的确认弹窗](docs/assets/screenshots/hostkey-trust.png)
*未知主机先看指纹，再决定是否信任。*

**界面**

- 深色与浅色两套主题，布局完全一致。
- 中英文界面可在设置中切换。
- 两套主题共用同一套布局，控件文字标签清晰，状态栏明确显示连接中、已连接、已断开、传输中，不用靠图标猜。

![新建 SSH 会话表单，含认证方式与转发选项](docs/assets/screenshots/session-form.png)

*会话设置：认证、代理、转发、登录脚本、日志记录。*

![同一个工作区的浅色主题](docs/assets/screenshots/light-theme.png)

*浅色主题下的同一个工作区。*

## 快速开始

当前 alpha 版本面向 **Windows 10/11 x64**。解压到任意目录，双击 `TermDeck.exe`：弹出控制台窗口、服务启动、浏览器自动打开并直接进入工作区——不安装、不写注册表、没有登录表单。

发布包按「更新单元」拆开，而不是一个大二进制：

```text
TermDeck-<版本>-Windows-x64\
├── TermDeck.exe        启动器（几乎不变，快捷方式指向它）
├── core\               引擎：HTTP/WebSocket、SSH、SFTP、存储、保险库
├── app\                界面（只改界面时替换这一个文件夹）
├── version.json        版本与组件清单
├── 先看这里-使用说明.txt
├── 文档\               使用手册、常见问题、更新日志、许可协议、截图
└── data\               首次启动生成，是你的数据，备份就备份它
```

因此升级很省事：升级引擎只换 `core\`，改界面只换 `app\`，`TermDeck.exe` 与 `data\` 原地不动。

从源码构建需要 Go 1.27 与 Node.js 20.19+（或 22.12+）：

```powershell
# 先构建 web/dist，再构建 bin\TermDeck.exe（启动器）与 bin\core\termdeck-core.exe（引擎）
.\scripts\build.ps1

# 可选：生成 dist\ 下的发布目录与 zip
.\scripts\package-alpha.ps1
```

首次启动未预设口令时，TermDeck 会生成随机管理员口令，在控制台打印一次并写入 `data\initial-admin.txt`（仅当前账号可读）。

想改回「每次都要输入账号口令」，在设置里把保险库保护模式切到**标准**或**严格**即可。

日常会用到的配置：

| 配置项 | 说明 |
| --- | --- |
| 监听地址 | `TERMDECK_LISTEN`，默认 `127.0.0.1:49467` |
| 数据目录（数据库、保险库密钥、日志） | `TERMDECK_DATA_DIR`，默认 `data\` |
| SFTP 本地栏根目录 | `TERMDECK_LOCAL_ROOT` |
| 日志级别 | `TERMDECK_LOG_LEVEL` |

`data\` 不要提交进版本库：里面有保险库密钥和会话数据库。完整说明见[配置参考](docs/reference/configuration.md)。

## 文档

- [公开文档索引](docs/README.md)
- [安装部署](docs/user-guide/installation.md) · [使用指南](docs/user-guide/usage.md) · [常见问题与排查](docs/user-guide/faq.md)
- [系统架构](docs/developer-guide/architecture.md) · [开发环境与构建](docs/developer-guide/development.md)
- [HTTP 接口](docs/reference/http-api.md) · [配置参考](docs/reference/configuration.md) · [兼容性](docs/reference/compatibility.md)
- [发布版本](https://github.com/bloodarea/TermDeck/releases) · [更新日志](CHANGELOG.md) · [参与贡献](CONTRIBUTING.md)

## 当前状态

版本 **0.3.0-alpha.5**：日常可用，但仍属 alpha。已知限制都是有意为之：

- 以 Windows 为主。分发包是 Windows x64；本地终端和便捷模式的保险库都依赖 Windows 提供的能力。
- 只有一个管理员账号，暂不支持多用户与权限分级。
- 不内置 HTTPS。默认只监听本机；如需对外提供服务，请自行在前面加带 TLS 的反向代理。
- 服务重启后登录态失效，需要重新登录并解锁保险库。
- 备份不含凭据；恢复之后需要重新录入密码和私钥。
- 主机状态取自标准系统文件与命令，锁得很死、只给受限 shell 的主机可能只能报出部分指标。
- 部分能力依赖环境：X11 需要本机 X 服务器，串口需要真实或虚拟 COM 口，严格模式的保险库与创建它的那台机器绑定。

## 许可证

[MIT](LICENSE)。仓库中的图标与截图均属本项目所有，README 使用的原图见 [docs/assets](docs/assets)。
