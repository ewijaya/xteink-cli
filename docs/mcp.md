# MCP Server (`xteink mcp`)

`xteink mcp` exposes your XTEINK XT-Cloud workspace to AI agents over stdio JSON-RPC 2.0.

## Security Model

- **No `login` tool is exposed.** Sign in once in your own terminal (`xteink login`) so passwords and `xt_token` values never enter agent chat logs.
- Use `--allow-dir <dir>` to restrict `send_file` and `prep_wallpaper` to a single folder (such as `~/Books`).
- Use `--read-only` to disable all write/upload/cancel tools.

## Client Setup

```bash
# Claude Code
claude mcp add -s user xteink -- xteink mcp

# Codex
codex mcp add xteink -- xteink mcp

# Restricted read-only / sandboxed example
claude mcp add -s user xteink -- xteink mcp --allow-dir ~/Books
```

## Available Tools

| Tool | Mode | Description |
| --- | --- | --- |
| `whoami` | Read | Show signed-in XT-Cloud account metadata |
| `list_devices` | Read | List bound XTEINK devices, firmware, and screen sizes |
| `list_tasks` | Read | Inspect cloud delivery tasks for a device |
| `list_books` | Read | List reading library with progress % and reading duration |
| `get_bookmarks` | Read | Fetch bookmarks and text excerpts for a book |
| `export_reading` | Read | Export reading progress & bookmarks as Markdown or JSON |
| `send_file` | Write | Upload a local file and queue delivery to a device |
| `send_url` | Write | Extract a web page and queue it to a device |
| `send_text` | Write | Send plain text notes as a `.txt` book to a device |
| `prep_wallpaper` | Write | Prepare `.xth`/`.xtg`/`.png` wallpaper and optionally push it |
| `cancel_task` | Write | Cancel or delete a pending cloud delivery task |
