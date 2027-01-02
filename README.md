<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/logo-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/logo-light.png">
  <img src="docs/logo-light.png" alt="xteink-cli" width="370">
</picture>

<br />

**An unofficial XTEINK XT-Cloud CLI, TUI, and MCP server for you and your AI agents.**

English · [简体中文](README_zh.md)

Send e-books, web articles, notes, fonts, and e-ink wallpapers to your XTEINK reader (`X3`, `X4`, `X4Pro`) running stock **Licorice OS** via XT-Cloud, export your reading progress & bookmarks to Markdown/JSON, and connect your reader to Claude Code, Codex, and any MCP client.

<p>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/ewijaya/xteink-cli?style=flat-square" alt="Go version" /></a>
  <a href="https://github.com/ewijaya/xteink-cli/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/ewijaya/xteink-cli/ci.yml?style=flat-square&label=CI" alt="CI" /></a>
  <a href="https://github.com/ewijaya/xteink-cli/releases"><img src="https://img.shields.io/github/v/release/ewijaya/xteink-cli?style=flat-square&include_prereleases" alt="Release" /></a>
  <a href="docs/mcp.md"><img src="https://img.shields.io/badge/MCP-stdio%20server-E85D2A?style=flat-square" alt="MCP Server" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-green?style=flat-square" alt="MIT License" /></a>
</p>

<p>
  <a href="#install">Install</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#terminal-interface">Terminal UI</a> ·
  <a href="#commands">Commands</a> ·
  <a href="#reading-progress--bookmarks-export">Reading &amp; Export</a> ·
  <a href="#e-ink-wallpaper-prep">Wallpaper Prep</a> ·
  <a href="#agent--mcp-setup">Agent &amp; MCP</a> ·
  <a href="#documentation">Docs</a>
</p>

</div>

<p align="center">
  <img src="docs/tui-preview.png" width="100%" alt="xteink tui showing reading progress, tabs, and keyboard controls" /><br />
  <em>Books view in <code>xteink tui</code> with a sample library.</em>
</p>

> [!NOTE]
> **Unofficial project.** `xteink-cli` is a community-built client for [XT-Cloud](https://xtcloud.xteink.com/device) and is not affiliated with or endorsed by XTEINK.

## Firmware Compatibility

`xteink-cli` is built specifically for XTEINK readers (`X3`, `X4`, `X4Pro`) running official stock **Licorice OS** bound to **XT-Cloud**.

- **Supported:** Stock **Licorice OS (XTOS)** with XT-Cloud enabled (`send`, `tasks`, `devices`, `books`, `bookmarks`, `export`, `tui`, `mcp`, and the headless relay).
- **Not supported:** Community custom firmwares that do not connect to XT-Cloud, such as **CrossPoint** or **CrossInk**. *(The offline `xteink wallpaper` converter can still generate local `.xth`/`.xtg` files without `--send`.)*

## Features

📤 **Send files to device** — push `.epub`, `.txt`, `.xtc`, `.xtch`, `.xtcz`, `.pdf`, `.mobi`, `.azw3`, images, fonts (`.ttf`, `.otf`, `.xtf`, `.xtsf`), and `.xtapp` packages via Aliyun OSS signed uploads with instant-upload deduplication\
🌐 **Send web links** — extract clean readable article text from any URL (with optional `--summary`)\
📝 **Send notes & clipboard** — push quick notes or pipe `pbpaste` directly into `/Pushed Books/`\
📚 **Reading progress & bookmarks** — browse your entire XT-Cloud library, reading time, completion stats, and saved excerpts\
🗂️ **Markdown & JSON export** — export reading progress & bookmarks to a single Notion/Obsidian Markdown file, a `--split` per-book vault with YAML frontmatter, or structured JSON\
🖼️ **Native e-ink wallpaper prep** — pure-Go resize, crop, tone tuning, Floyd-Steinberg / Atkinson dithering, and byte-accurate `.xth` (4-level grayscale) & `.xtg` (1-bit) encoding — zero external dependencies ([Wallpaper guide](docs/wallpaper.md))\
🖥️ **Interactive terminal UI** — full-screen Bubble Tea workspace (`xteink tui`) for books, sending, cloud tasks, and devices ([TUI guide](docs/tui.md))\
☁️ **Cloud task queue** — inspect, watch (`--wait` / `tasks watch`), and cancel pending device deliveries\
🔐 **Fail-closed secret storage** — stores tokens strictly in OS Keychain or managed secret stores (`systemd` `CREDENTIALS_DIRECTORY` / `XTEINK_SECRET_DIR`), refusing to save if neither is available; supports overseas (`cc`) & China (`cn`) regions\
🛰️ **Headless scoped relay** — self-host `xteink relay serve` (VPS + Cloudflare Tunnel) or deploy the zero-VPS [Cloudflare Worker](deploy/cloudflare-worker/) so cloud assistants (**ChatGPT Dots**, **Claude Duet**) can push EPUBs/URLs and check tasks without ever seeing your XT-Cloud credentials ([Headless Relay guide](docs/headless-relay.md))\
🤖 **AI Agent & MCP native** — stable `--json` envelope, semantic exit codes, local `xteink mcp` stdio server + scoped Remote MCP (`/mcp`), and bundled `SKILL.md` ([MCP guide](docs/mcp.md))

---

## Install

> [!WARNING]
> **Upgrading from v0.1.0?** If the OS keyring failed or was disabled, v0.1.0 could save tokens and, with `--remember`, your password in an unencrypted file. Avoid `--remember` on v0.1.0. Upgrade to **v0.2.0 or later** and [check for leftover credentials](docs/usage.md#upgrading-from-v010). Upgrading does not remove the old file.
>
> The relay and stricter storage checks require v0.2.0 or later. Run `xteink version` to check your installation.

### Go install (macOS / Linux / Windows)

```bash
go install github.com/ewijaya/xteink-cli/cmd/xteink@latest
```

### Homebrew (macOS / Linux)

```bash
brew install ewijaya/tap/xteink-cli
# Already installed?
# brew update && brew upgrade ewijaya/tap/xteink-cli
```

### Install script (macOS / Linux)

```bash
curl -fsSL https://raw.githubusercontent.com/ewijaya/xteink-cli/main/install.sh | sh
```

### Build from source

```bash
git clone https://github.com/ewijaya/xteink-cli.git
cd xteink-cli
make build
./bin/xteink version
```

---

## Quick start

### 1. Sign in

**Email or phone + password:**

```bash
xteink login
```

By default, login saves session tokens. Add `--remember` only if you want to save your password alongside them for automatic re-login. [Storage options and upgrade instructions](docs/usage.md#upgrading-from-v010)

**Google / Apple Sign-In accounts (no password):**

Sign in at `https://xtcloud.xteink.com/device` (or `https://www.xteink.cn/device` for China accounts), copy `localStorage.getItem('xt_token')` from DevTools Console, and import it securely. Quotes around the pasted value are fine:

```bash
xteink login --token -
```

### 2. Verify your account & XTEINK device

```bash
xteink doctor
xteink devices
```

### 3. Send your first file, link, or note

```bash
xteink send ./book.epub
xteink send --url 'https://paulgraham.com/read.html'
xteink send --text 'Hello from xteink-cli' --title 'Quick Note'
```

> [!TIP]
> XT-Cloud delivers through a cloud queue. `xteink send` returns `queued` (`pending`) immediately and your reader pulls the file when online. Pass `--wait` or run `xteink tasks watch` to monitor delivery.

---

## Terminal interface

Launch the full-screen interactive workspace:

```bash
xteink tui
```

| Key | Action |
| --- | --- |
| `1`–`4` or `Tab` | Switch views: **Books**, **Send**, **Tasks**, **Devices** |
| `j` / `k` or `↑` / `↓` | Move selection |
| `/` | Filter books by title |
| `Enter` | Open bookmarks (Books), send (Send), or set default device (Devices) |
| `e` | Export selected book + bookmarks to Markdown |
| `Ctrl+T` | Cycle Send mode (**File Path** / **Web URL** / **Text Note**) |
| `x` | Cancel selected cloud task (Tasks) |
| `r` | Refresh from XT-Cloud |
| `q` | Quit |

See [Terminal interface](docs/tui.md) for full details.

---

## Commands

Every command supports `--json` for scripts and AI agents, `-d/--device` to target a specific reader, and `-v/--verbose` for redacted HTTP tracing.

| Task | Command |
| --- | --- |
| Sign in (email/password or `--token -`) | `xteink login` |
| Diagnose API, auth, devices & queue | `xteink doctor` |
| Show signed-in account & JWT expiry | `xteink whoami` |
| List bound devices / set default | `xteink devices` · `xteink devices use "XTEINK X4Pro"` |
| Send e-book, image, font, or `.xtapp` | `xteink send ./book.epub` |
| Preview upload & MD5 without sending | `xteink send ./book.epub --dry-run` |
| Extract & send a web page | `xteink send --url 'https://example.com/essay'` |
| Send a quick note or piped stdin | `pbpaste \| xteink send --text - --title 'Clipboard'` |
| Inspect, watch, or cancel cloud tasks | `xteink tasks` · `xteink tasks watch` · `xteink tasks rm <id>` |
| View reading library & progress | `xteink books` · `xteink books --search "Christie"` |
| View bookmarked books / excerpts | `xteink bookmarks` · `xteink bookmarks "Monte Cristo"` |
| Export reading notes to Markdown/JSON | `xteink export --out reading.md` · `xteink export --split --out ./vault` |
| Prepare `.xth`/`.xtg` wallpaper & send | `xteink wallpaper ./photo.jpg --dither-algo atkinson --send` |
| Launch interactive TUI | `xteink tui` |
| Run stdio MCP server | `xteink mcp` |

---

## Reading progress & bookmarks export

Export your complete reading library (progress %, reading time, finished status) and all saved bookmarks/excerpts directly into **Obsidian**, **Notion**, **Calibre**, or agent pipelines:

```bash
# Single Obsidian/Notion-ready Markdown document with summary table + excerpts
xteink export --out reading-notes.md

# Split vault: INDEX.md + one YAML-frontmatter .md file per book
xteink export --split --out ./reading-vault

# Machine-readable JSON export
xteink export --format json --out library.json

# Filter to one book or only books with bookmarks
xteink export --book "Monte Cristo" --out monte-cristo.md
xteink export --bookmarks-only --out highlights.md
```

---

## E-ink wallpaper prep

Pure-Go e-ink image processor with zero external binaries — outputs native **`.xth`** (2-bit 4-level grayscale) and **`.xtg`** (1-bit monochrome) files byte-compatible with XT-Cloud's Image Maker, sized to your bound device (`480×800` for X4/X4Pro, `528×792` for X3):

```bash
# Convert any PNG/JPG/GIF/BMP/WebP to native 4-level .xth + visual PNG preview
xteink wallpaper ./photo.jpg --dither-algo atkinson --contrast 12 --preview ./preview.png

# Prepare and push straight to your X4Pro in one command
xteink wallpaper ./photo.jpg --send

# 1-bit monochrome .xtg for crisp line art or diagrams
xteink wallpaper ./sketch.png --format xtg --fit contain --bg white --sharpen 20
```

See the [Wallpaper guide](docs/wallpaper.md) for all tuning flags.

---

## Agent & MCP setup

Sign in once in your own terminal (`xteink login`) so credentials never enter chat logs. By design, `xteink mcp` exposes **no `login` tool**.

### MCP server

```bash
# Claude Code
claude mcp add -s user xteink -- xteink mcp

# Codex
codex mcp add xteink -- xteink mcp

# Sandboxed / read-only variants
xteink mcp --allow-dir ~/Books
xteink mcp --read-only
```

Exposed MCP tools: `whoami`, `list_devices`, `list_tasks`, `list_books`, `get_bookmarks`, `export_reading`, plus write tools `send_file`, `send_url`, `send_text`, `prep_wallpaper`, and `cancel_task` (hidden in `--read-only`).

### Claude Code plugin & `SKILL.md`

This repo includes `.claude-plugin/plugin.json`, `.claude-plugin/marketplace.json`, and `skills/xteink-cli/SKILL.md`:

```text
/plugin marketplace add ewijaya/xteink-cli
/plugin install xteink-cli@xteink-cli-marketplace
```

### JSON envelope & exit codes

Every CLI command supports `--json` returning `{ "ok": true, "data": ... }` or `{ "ok": false, "error": { "code": "...", "message": "..." } }`:

| Exit Code | Meaning |
| --- | --- |
| `0` | Success |
| `1` | General error |
| `2` | Invalid usage / flags |
| `3` | Device or resource not found / ambiguous device |
| `4` | Not authenticated or session expired |
| `5` | Upstream XT-Cloud / OSS error |

---

## Documentation

| Guide | Covers |
| --- | --- |
| [Usage guide](docs/usage.md) | Regions (`cc`/`cn`), auth methods, file routing, reading & export |
| [Terminal interface](docs/tui.md) | `xteink tui` tabs, filters, bookmark viewer, keybindings |
| [Wallpaper prep](docs/wallpaper.md) | Native `.xth`/`.xtg` specs, dithering, fit modes, tuning |
| [MCP server](docs/mcp.md) | Agent setup, `--allow-dir`, `--read-only`, tool schemas |
| [Headless relay](docs/headless-relay.md) | Serverless Cloudflare Worker & VPS relay for ChatGPT Dots / Claude Duet, setup & revocation |

---

## Environment variables

| Variable | Purpose |
| --- | --- |
| `XTEINK_TOKEN` / `XT_TOKEN` | Bearer token override (CI / headless) |
| `XTEINK_REGION` | Region override (`cc` or `cn`) |
| `XTEINK_BASE_URL` | Custom API origin override |
| `XTEINK_CONFIG_DIR` | Override `~/.config/xteink-cli` |
| `XTEINK_NO_KEYRING` | Set `1` to disable the OS keyring. Saving then requires a writable managed secret directory. |
| `XTEINK_LANG` | Language for prompts, common errors, and the TUI: `en` or `zh` (Simplified Chinese). Defaults to your locale (`LC_ALL`, `LC_MESSAGES`, `LANG`). `--json` output stays English. |

## Roadmap

- [x] **v0.1** — Auth (email/password + OAuth token), Keychain storage, `doctor`, `devices`, `send` (files, URLs, notes), `tasks`, `--json`, `mcp`, `SKILL.md`
- [x] **v0.2** — Interactive Bubble Tea TUI (`xteink tui`), `docs/` guides, logo branding & TUI preview
- [x] **v0.3** — Reading progress & bookmarks (`books`, `bookmarks`, `export` to Markdown/split vault/JSON), pure-Go native `.xth`/`.xtg` wallpaper prep (`wallpaper`)
- [x] **v0.4** — Published [release binaries](https://github.com/ewijaya/xteink-cli/releases/latest) and the [Homebrew formula](https://github.com/ewijaya/homebrew-tap/blob/main/Formula/xteink-cli.rb) for v0.2.0. [GoReleaser workflow](.github/workflows/release.yml) configured for manual runs.

## License

[MIT](LICENSE)
