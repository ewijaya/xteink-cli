---
name: xteink-cli
description: Send e-books, images, fonts, web articles, and text notes to an XTEINK e-reader (X3, X4, X4Pro) via the `xteink` CLI or `xteink mcp` server. Use when the user asks to push files, URLs, or text to their XTEINK device, check bound devices, or inspect/cancel XT-Cloud delivery tasks.
---

# XTEINK XT-Cloud CLI (`xteink`)

Use `xteink` (with `--json` for structured parsing) or the `xteink mcp` tools to interact with the user's XTEINK e-reader via XT-Cloud.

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

2. **Send a file (EPUB, TXT, XTCZ, PNG/JPG, TTF/XTSF, XTAPP):**
   ```bash
   xteink send ./book.epub --device <device_id> --json
   ```
   Preview without uploading first with `--dry-run`.

3. **Send a web article:**
   ```bash
   xteink send --url "https://example.com/essay" --device <device_id> --json
   ```
   Add `--summary` only if the user asks for an AI summary.

4. **Send a text note or excerpt:**
   ```bash
   xteink send --text "Excerpt text..." --title "My Note" --device <device_id> --json
   ```

5. **Check or cancel cloud delivery tasks:**
   ```bash
   xteink tasks --device <device_id> --json
   xteink tasks rm <task_id> --device <device_id> --json
   ```
   Remember that `send` queues a task (`status: pending` / `queued`); the reader downloads it when online.
