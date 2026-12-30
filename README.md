<p align="center">
  <img src="docs/assets/readme-banner.png" alt="TermDeck — an SSH workspace that runs in your browser" width="100%">
</p>

<h1 align="center">TermDeck</h1>
<p align="center">Run your servers from a browser tab — terminal, file manager and host health in one place.</p>
<p align="center"><a href="README.zh.md">中文</a></p>

<p align="center">
  <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.27-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.27"></a>
  <a href="https://react.dev/"><img src="https://img.shields.io/badge/React-19-61DAFB?style=flat-square&logo=react&logoColor=black" alt="React 19"></a>
  <a href="https://www.typescriptlang.org/"><img src="https://img.shields.io/badge/TypeScript-5.9-3178C6?style=flat-square&logo=typescript&logoColor=white" alt="TypeScript 5.9"></a>
  <a href="https://vite.dev/"><img src="https://img.shields.io/badge/Vite-8-646CFF?style=flat-square&logo=vite&logoColor=white" alt="Vite 8"></a>
  <a href="https://sqlite.org/"><img src="https://img.shields.io/badge/SQLite-3-003B57?style=flat-square&logo=sqlite&logoColor=white" alt="SQLite 3"></a>
  <a href="docs/reference/compatibility.md"><img src="https://img.shields.io/badge/platform-Windows%20x64-0078D4?style=flat-square&logo=windows&logoColor=white" alt="Platform: Windows x64"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/bloodarea/TermDeck?style=flat-square" alt="License"></a>
  <a href="https://github.com/bloodarea/TermDeck/releases"><img src="https://img.shields.io/github/v/release/bloodarea/TermDeck?style=flat-square&include_prereleases" alt="Latest release"></a>
</p>

## What Is This?

TermDeck is a self-hosted SSH workspace for people who look after servers. One small program runs on your own Windows machine, listens only on `127.0.0.1`, and serves the whole interface to your browser. Terminals, a two-pane file manager, host health, saved session groups and quick commands all live in one tab.

There is nothing to install on the servers you manage — every feature works over a normal SSH connection: no extra service, no extra port and no extra account. Because the client is just a browser, the same workspace is one click away on any machine that can reach it.

It is a good fit if you keep a list of Linux boxes, NAS units, switches and serial consoles, and you are tired of juggling a terminal client, a separate SFTP program and a pile of host notes.

## The Problem It Solves

Day-to-day server work is scattered across tools:

- a terminal client for shells, another program for file transfer, a third for port forwarding;
- host lists that live in one tool and cannot be exported cleanly when you move machines;
- a `top` window in one tab while you edit a config file in another, with no idea which of those sessions was production;
- credentials in plain text files or in a shared spreadsheet, because the client makes saving them awkward.

TermDeck puts those pieces behind one login: sessions are grouped and searchable, credentials stay encrypted on the server side, file transfer is a second tab of the same connection, and health figures come from the same session you are already using. The interface ships in dark and light themes and in Chinese and English.

![TermDeck home screen with grouped sessions in the sidebar](docs/assets/screenshots/workspace-home.png)

*Sessions grouped by environment, one click to connect.*

![An SSH terminal session inside TermDeck](docs/assets/screenshots/terminal.png)

*A live SSH terminal, with host health in the status bar.*

## Features

**Terminal and protocols**

- SSH with password, private key or keyboard-interactive login; per-session proxy and jump host.
- Telnet, serial console and a local Windows terminal, so network gear and switches use the same window as servers.
- Multiple tabs and split panes; a session keeps running while you switch tabs.
- Copy, paste, search in scrollback, adjustable font and scrollback size, and per-session encoding.

**Session management**

- Create, clone, edit, reorder and search sessions; organise them into groups such as *production* or *network*.
- Optional per-session login script, remark and colour tag.
- Export and import session lists between machines; credentials are never part of the export.
- Full backup and restore of the workspace data.

**File transfer**

- Browse local and remote directory trees side by side over the existing SSH session. Filter by name, compare sizes of matching files, or navigate both panes together.
- Choose files in the browser or enter a path under the engine’s configured local root. Preview a file or a whole directory tree and confirm the remote destination before uploading by path.
- Pause and resume uploads and downloads in the queue. Browser uploads send large disk images in 4 MiB chunks. After a page reload, reselect the original file to resume within 24 hours of the last activity, provided the engine has stayed running.

![Two-pane SFTP file manager: local folder on the left, remote server on the right](docs/assets/screenshots/sftp.png)
*SFTP opens as a second tab of the connection you already have — no second login.*

**Host health from the same connection**

- CPU, memory, disk, network rate and uptime, collected over the SSH session itself.
- Linux hosts are read from `/proc`; Windows hosts are sampled with native calls.
- Values appear in the status bar and in the server info panel, and stay empty when a host cannot report them rather than showing invented numbers.

**Working faster**

- Quick commands: save the commands you type repeatedly and send them with one click.
- Batch command: pick several sessions from a list, review the targets, then send one command to all of them. Nothing connects on your behalf and the dialog says so.
- Session logs saved to disk, readable and downloadable later.

![Batch command dialog listing target sessions before sending](docs/assets/screenshots/batch-command.png)

**Connecting through networks**

- HTTP/SOCKS5 proxy and SSH jump host per session.
- Local, remote and dynamic (SOCKS5) port forwarding rules stored with the session.
- X11 forwarding is available when the machine running TermDeck has an X server; without one, the session still works and simply has no X display.

**Security**

- One administrator account; credentials are encrypted on the server side and never handed to the browser in clear text.
- Three vault protection modes — convenience (unlocks automatically on the same machine), standard (password on every start) and strict (password plus this machine only), with an optional one-time recovery code.
- First connection to a host shows its key fingerprint and asks you to confirm; later changes are refused until you accept them.
- In the default convenience mode there is no login form, but access is still gated: every start mints a new one-time access token, the launcher opens the browser with it, and the token is exchanged for an HttpOnly session cookie and removed from the address bar immediately. Opening `127.0.0.1:49467` without the token only shows a hint page.
- Login attempts are rate limited, the app listens on loopback only by default, and sessions are invalidated when the service restarts.

![First-connection dialog showing an SSH host key fingerprint for review](docs/assets/screenshots/hostkey-trust.png)
*Unknown hosts are shown with their fingerprint before anything is trusted.*

**Interface**

- Dark and light themes, both following the same layout.
- Chinese and English interface, switchable in settings.
- One layout for every theme, readable control labels, and explicit connection states in the status bar (connecting, connected, disconnected, transferring) instead of icons you have to interpret.

![New SSH session form with authentication and forwarding options](docs/assets/screenshots/session-form.png)

*Session settings: authentication, proxy, forwarding, login script, logging.*

![The same workspace in the light theme](docs/assets/screenshots/light-theme.png)

*Light theme, same workspace.*

## Quick Start

The alpha release targets **Windows 10/11 x64**. Unzip the package anywhere and double-click `TermDeck.exe`: a console window starts the service, your browser opens by itself, and you land straight in the workspace — no install, no registry, no login form.

The package is split into update units rather than one big binary:

```text
TermDeck-<version>-Windows-x64\
├── TermDeck.exe        launcher (stable; your shortcut points here)
├── core\               engine: HTTP/WebSocket, SSH, SFTP, storage, vault
├── app\                the interface (replace it to update the UI only)
├── version.json        version and component manifest
├── 先看这里-使用说明.txt
├── 文档\               manual, FAQ, changelog, licence, screenshots
└── data\               created on first start — your data, back this up
```

Updating is therefore cheap: replace `core\` for an engine update, `app\` for a UI update; `TermDeck.exe` and `data\` stay where they are.

Building from source needs Go 1.27 and Node.js 20.19+ (or 22.12+):

```powershell
# builds web/dist, then bin\TermDeck.exe (launcher) and bin\core\termdeck-core.exe (engine)
.\scripts\build.ps1

# optional: produce the distributable folder and zip under dist\
.\scripts\package-alpha.ps1
```

If you start it without a preset password, TermDeck generates a random administrator password, prints it once on the console and writes it to `data\initial-admin.txt` (readable only by your account).

To require a username and password on every start instead of the double-click experience, switch the vault protection mode to **standard** or **strict** in Settings.

Everyday settings:

| What | Where |
| --- | --- |
| Listen address | `TERMDECK_LISTEN`, default `127.0.0.1:49467` |
| Data folder (database, vault key, logs) | `TERMDECK_DATA_DIR`, default `data\` |
| Local pane root for SFTP | `TERMDECK_LOCAL_ROOT` |
| Log verbosity | `TERMDECK_LOG_LEVEL` |

Keep `data\` out of source control: it holds the vault key and the session database. Full details are in the [configuration reference](docs/reference/configuration.md).

## Documentation

- [Documentation index](docs/README.md)
- [Installation](docs/user-guide/installation.md) · [Using TermDeck](docs/user-guide/usage.md) · [FAQ and troubleshooting](docs/user-guide/faq.md)
- [Architecture](docs/developer-guide/architecture.md) · [Development setup](docs/developer-guide/development.md)
- [HTTP API](docs/reference/http-api.md) · [Configuration](docs/reference/configuration.md) · [Compatibility](docs/reference/compatibility.md)
- [Releases](https://github.com/bloodarea/TermDeck/releases) · [Changelog](CHANGELOG.md) · [Contributing](CONTRIBUTING.md)

Detailed documents are written in Chinese; the README is the English entry point.

## Status

The current version is **0.3.0-alpha.4**: usable day to day, but still an alpha. Known limits, all of them deliberate:

- Windows-first. The distributable package is Windows x64; the local terminal and the convenience vault mode rely on Windows facilities.
- One administrator account. There is no multi-user mode or per-user permission model yet.
- No built-in HTTPS. The service listens on loopback by default; if you expose it, put a reverse proxy with TLS in front of it.
- Login sessions end when the service restarts, and the vault must be unlocked again.
- Backups do not contain credentials; after a restore, passwords and keys have to be entered again.
- Remote host health is sampled from standard system files and commands, so hardened hosts with restricted shells may report fewer figures.
- Some capabilities depend on the environment: X11 needs a local X server, serial needs a real or virtual COM port, and strict vault mode is tied to the machine that created it.

## License

[MIT](LICENSE). All icons and screenshots in this repository belong to the project; see [docs/assets](docs/assets) for the originals used in this README.
