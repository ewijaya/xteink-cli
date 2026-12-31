# xteink-cli

An unofficial XTEINK XT-Cloud CLI and MCP server for you and your AI agents.

Send e-books, images, fonts, web articles, and text notes straight to your XTEINK e-reader (`X3`, `X4`, `X4Pro`, etc.) from your terminal, scripts, or AI coding agents (Claude Code, Codex, Antigravity, and any MCP client).

> [!NOTE]
> **Unofficial project.** `xteink-cli` is a community-built client for `xtcloud.xteink.com` and is not affiliated with or endorsed by XTEINK.

## Features

- **Send files** (`xteink send ./book.epub`) — e-books (`.epub`, `.txt`, `.xtc`, `.xtch`, `.xtcz`, `.pdf`, `.mobi`, `.azw3`), images (`.png`, `.jpg`, `.bmp`, `.xtg`, `.xth`), fonts (`.ttf`, `.otf`, `.xtf`, `.xtsf`), and `.xtapp` packages via Aliyun OSS signed upload + instant-upload deduplication.
- **Send web links** (`xteink send --url https://...`) — extract readable web page text via XT-Cloud (with optional `--summary` and `--no-clean`).
- **Send notes & clipboard text** (`xteink send --text "..."` or `pbpaste | xteink send --text -`) — packages UTF-8 text as `.txt` and pushes it directly to `/Pushed Books/`.
- **Device & task queue control** — list bound devices, set defaults/aliases, inspect cloud delivery tasks, wait for completion (`--wait` / `tasks watch`), or cancel queued tasks.
- **Secure credential storage** — interactive login stores tokens in the OS Keychain (macOS Keychain, Secret Service, Windows Credential Manager) with a `0600` file fallback. Passwords are never accepted as CLI flags.
- **AI Agent native** — `--json` envelope (`{ok, data, error}`), semantic exit codes, built-in `xteink mcp` stdio server (with `--read-only` and `--allow-dir` guardrails, and intentionally no `login` tool), plus a bundled `SKILL.md`.
- **Both regions supported** — auto-detects or targets overseas (`api-prod.xteink.cc`) and China (`api-prod.xteink.cn`).

## Install

### From source (Go 1.24+)

```bash
go install github.com/ewijaya/xteink-cli/cmd/xteink@latest
```

Or build locally:

```bash
git clone https://github.com/ewijaya/xteink-cli.git
cd xteink-cli
make build
./bin/xteink version
```

### Homebrew (once tagged release is published)

```bash
brew install ewijaya/tap/xteink-cli
```

## Quick Start

### 1. Sign in

**Email/phone + password accounts:**

```bash
xteink login
# or specify email and read password from stdin in scripts:
printf '%s\n' "$XTEINK_PASSWORD" | xteink login --email you@example.com --password-stdin
```

Add `--remember` if you want `xteink` to store your password in the OS Keychain so it can silently re-authenticate when your JWT expires (~14 days).

**Google / Apple Sign-In accounts (no password):**

1. Sign in at `https://xtcloud.xteink.com/device` in your browser.
2. Open DevTools Console and copy `localStorage.getItem('xt_token')`.
3. Import it without exposing the token in shell history:

```bash
xteink login --token -
```

### 2. Verify setup & devices

```bash
xteink doctor
xteink devices
xteink devices use "XTEINK X4Pro"
```

### 3. Send content to your e-reader

```bash
# Send e-books, images, or fonts (auto-routed to /Pushed Books, /Pushed Images, /Pushed Fonts)
xteink send ./essay.epub
xteink send ./cover.png --to "/Pushed Images"
xteink send ./book.epub --dry-run

# Extract and send a web page
xteink send --url "https://paulgraham.com/read.html"
xteink send --url "https://example.com/article" --summary

# Send a quick note or clipboard text
xteink send --text "Notes from today's meeting" --title "Meeting Notes"
pbpaste | xteink send --text - --title "Clipboard"

# Inspect or watch the cloud delivery queue
xteink tasks
xteink tasks watch
xteink tasks rm <task-id>
```

> **Note:** XT-Cloud uses a cloud delivery queue. `xteink send` reports `queued` as soon as the task is created; your e-reader downloads it when online. Use `--wait` or `xteink tasks watch` to monitor completion.

## AI Agent Integration

Sign in yourself in a terminal first (`xteink login`) so credentials never enter agent chat logs.

### MCP Server (`xteink mcp`)

Register `xteink mcp` as a local stdio MCP server:

```bash
# Claude Code
claude mcp add -s user xteink -- xteink mcp

# Codex
codex mcp add xteink -- xteink mcp
```

Optional guardrails:

```bash
# Restrict file uploads to a single folder
xteink mcp --allow-dir ~/Books

# Read-only mode (whoami, list_devices, list_tasks only)
xteink mcp --read-only
```

Exposed MCP tools:
- `whoami`
- `list_devices`
- `list_tasks`
- `send_file` *(disabled in `--read-only`)*
- `send_url` *(disabled in `--read-only`)*
- `send_text` *(disabled in `--read-only`)*
- `cancel_task` *(disabled in `--read-only`)*

### CLI JSON Mode & Exit Codes

Every command supports `--json` returning:

```json
{
  "ok": true,
  "data": { ... }
}
```

or on error:

```json
{
  "ok": false,
  "error": {
    "code": "auth_expired",
    "message": "XT-Cloud session expired or unauthorized; run `xteink login` to re-authenticate"
  }
}
```

| Exit Code | Meaning |
|---|---|
| `0` | Success |
| `1` | General error |
| `2` | Invalid usage / flags |
| `3` | Device or resource not found / ambiguous device |
| `4` | Not authenticated or session expired |
| `5` | Upstream XT-Cloud / OSS error |

## Environment Variables

| Variable | Purpose |
|---|---|
| `XTEINK_TOKEN` / `XT_TOKEN` | Bearer token override (for CI / headless environments) |
| `XTEINK_REGION` | Region override (`cc` or `cn`) |
| `XTEINK_BASE_URL` | Custom API origin override |
| `XTEINK_CONFIG_DIR` | Override `~/.config/xteink-cli` |
| `XTEINK_NO_KEYRING` | Set `1` to force `0600` file storage instead of OS Keychain |

## Roadmap

- [x] **v0.1:** Email/password & token login, OS Keychain storage, `doctor`, `devices`, `send` (file/URL/text), `tasks`, `--json`, `mcp` server, `SKILL.md`
- [ ] **v0.2:** Interactive TUI (`xteink tui`), `install.sh`, Homebrew tap release automation
- [ ] **v0.3:** Export reading progress, bookmarks, and notebooks to Markdown/JSON

## License

MIT
