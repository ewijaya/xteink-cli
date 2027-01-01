---
name: xteink-cli
description: Send e-books, images, fonts, web articles, and text notes to an XTEINK e-reader (X3, X4, X4Pro), export reading progress and bookmarks, prepare e-ink wallpapers (.xth/.xtg), or launch the TUI via the `xteink` CLI or `xteink mcp` server.
---

# XTEINK XT-Cloud CLI (`xteink`)

Use `xteink` (with `--json` for structured parsing) or the `xteink mcp` tools to interact with the user's XTEINK e-reader running stock **Licorice OS** via XT-Cloud.

> **Firmware note:** Cloud sending and library sync require official **Licorice OS** bound to XT-Cloud. Custom firmwares that do not use XT-Cloud (such as **CrossPoint** or **CrossInk**) are not supported, except for offline local wallpaper conversion (`xteink wallpaper` without `--send`).

## Authentication rule (CRITICAL)

- **Never ask the user to paste their password or `xt_token` into chat.**
- If `xteink` returns exit code `4` (`not_authenticated` or `auth_expired`), tell the user to authenticate in their own terminal:
  - Email/password: `xteink login`
  - Google/Apple OAuth: `xteink login --token -`

## Common workflows

1. **Verify setup & find target device:**
   ```bash
   xteink doctor --json
   xteink devices --json
   ```
   If multiple devices are bound, pass `--device <device_id>` explicitly on every command.

2. **Send a file (EPUB, TXT, XTCZ, PNG/JPG, XTH/XTG, TTF/XTSF, XTAPP):**
   ```bash
   xteink send ./book.epub --device <device_id> --json
   ```
   Preview without uploading first with `--dry-run`.
   With several files, one failure does not stop the rest: the command exits non-zero with `partial_failure` and the JSON error `data` lists `results` (queued) and `failures`. Retry only the paths in `failures`.

3. **Send a web article or text note:**
   ```bash
   xteink send --url 'https://example.com/essay' --device <device_id> --json
   xteink send --text 'Excerpt text...' --title 'My Note' --device <device_id> --json
   ```

4. **Check or cancel cloud delivery tasks:**
   ```bash
   xteink tasks --device <device_id> --json
   xteink tasks rm <task_id> --device <device_id> --json
   ```
   Remember that `send` queues a task (`status: pending` / `queued`); the reader downloads it when online.

5. **Inspect reading progress, bookmarks, and export notes:**
   ```bash
   xteink books --json
   xteink bookmarks --json
   xteink bookmarks "Book Title" --json
   xteink export --format md --out reading-notes.md
   xteink export --split --out ./reading-vault
   ```

6. **Prepare native e-ink wallpapers (`.xth` 4-level / `.xtg` 1-bit) and push:**
   ```bash
   xteink wallpaper ./photo.jpg --format xth --dither-algo atkinson --preview ./preview.png
   xteink wallpaper ./photo.jpg --send --device <device_id> --json
   ```
