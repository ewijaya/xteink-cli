# Usage Guide

## Firmware Compatibility

`xteink-cli` works through **XT-Cloud**, so cloud delivery and library features (`send`, `tasks`, `devices`, `books`, `bookmarks`, `export`, `tui`, `mcp`, and the headless relay) require an XTEINK reader (`X3`, `X4`, `X4Pro`) running official stock **Licorice OS** bound to an XT-Cloud account.

Custom firmwares that do not connect to XT-Cloud (such as **CrossPoint** or **CrossInk**) are **not supported** for cloud sending or syncing. (Offline `xteink wallpaper` conversion without `--send` still works locally to produce `.xth`/`.xtg` files.)

## Upgrading from v0.1.0

If keyring storage failed or was disabled, v0.1.0 could write session tokens to an unencrypted, owner-only file. With `login --remember`, the file could also contain your password.

1. Upgrade to v0.2.0 or later and verify with `xteink version`.
2. Check for `~/.config/xteink-cli/credentials.json` without printing or sharing it. If you set `XTEINK_CONFIG_DIR`, check that directory instead. Otherwise, if you set `XDG_CONFIG_HOME`, check its `xteink-cli` subdirectory.
3. Remove the legacy `credentials.json` if present. Neither upgrading nor running `logout` on v0.2.0 removes it. If others may have accessed it, revoke affected sessions where possible and change any saved password.
4. Run `xteink login` if needed. Check the reported storage backend.

In v0.2.0, saving requires a working OS keyring or a writable managed secret directory (`XTEINK_SECRET_DIR` or `CREDENTIALS_DIRECTORY`). The CLI writes unencrypted JSON inside a configured directory. Use a protected secret mount and restrict access. If neither backend is available, saving fails.

## Authentication & Regions

`xteink-cli` supports both XT-Cloud regions:

- **Overseas (`cc`):** `https://api-prod.xteink.cc`
- **China (`cn`):** `https://api-prod.xteink.cn`

By default, `xteink login` uses `--region auto`, trying `cc` first and falling back to `cn`.

Each region has its own web portal, where you sign in and can copy a browser token:

- **Overseas (`cc`):** `https://xtcloud.xteink.com/device`
- **China (`cn`):** `https://www.xteink.cn/device` (phone or email + password; no Google/Apple sign-in)

### Email / Phone + Password

```bash
xteink login
xteink login --email you@example.com --region cc
```

To allow silent re-login when your ~14-day JWT expires, opt into saving your password alongside the session tokens:

```bash
xteink login --remember
```

For headless/scripted login without exposing passwords in shell arguments:

```bash
printf '%s\n' "$XTEINK_PASSWORD" | xteink login --email you@example.com --password-stdin
```

### Google / Apple Sign-In Accounts

Accounts created exclusively via Google or Apple OAuth do not have an XT-Cloud password. Import your browser token instead:

1. Sign in at `https://xtcloud.xteink.com/device` (China accounts: `https://www.xteink.cn/device`).
2. Open DevTools Console and copy `localStorage.getItem('xt_token')`.
3. Run:
   ```bash
   xteink login --token -
   ```

## Language

Prompts, common error messages, and the TUI follow your locale: any `LC_ALL`, `LC_MESSAGES`, or `LANG` value starting with `zh` selects Simplified Chinese. Override with `XTEINK_LANG=zh` or `XTEINK_LANG=en`. `--json` output, error codes, flags, and `--help` text stay English. See [README_zh.md](../README_zh.md) for the Chinese README.

## Sending Content

### Files

Files are routed automatically by extension:

| Type | Extensions | Upload Prefix | Default Device Folder |
| --- | --- | --- | --- |
| E-books & docs | `.epub`, `.txt`, `.md`, `.pdf`, `.mobi`, `.azw3`, `.xtc`, `.xtch`, `.xtcz` | `uploads/book` | `/Pushed Books` |
| Images & wallpapers | `.xth`, `.xtg`, `.png`, `.jpg`, `.jpeg`, `.bmp`, `.webp`, `.bin` | `uploads/image` | `/Pushed Images` |
| Fonts | `.ttf`, `.otf`, `.xtf`, `.xtsf` | `uploads/font` | `/Pushed Fonts` |
| Apps | `.xtapp` | `uploads/book` | `/Pushed Apps` |

Override the target folder or filename with `--to`:

```bash
xteink send ./book.epub --to "/Reading/SciFi"
xteink send ./book.epub --to "/Reading/Dune.epub"
```

### Sending several files

`xteink send ./books/*.epub` keeps going when one file fails. The files that worked are still queued. A summary of the failures goes to stderr. The command then exits non-zero with `partial_failure` (or `send_failed` if nothing was queued). With `--json`, the error envelope's `data` lists both `results` and `failures`. After an authentication error, the remaining files are marked `skipped` instead of being tried.

Each file, URL, or note gets its own time limit: 10 minutes by default. For very large files or slow connections, raise it:

```bash
xteink send ./manga/*.xtcz --timeout 30m
```

### Web Articles

```bash
xteink send --url 'https://paulgraham.com/read.html'
xteink send --url 'https://example.com/essay' --summary
xteink send --url 'https://example.com/raw' --no-clean
```

### Notes & Clipboard

```bash
xteink send --text 'Key takeaways from chapter 3' --title 'Chapter 3'
pbpaste | xteink send --text - --title 'Clipboard'
```

## Reading Progress, Bookmarks & Export

```bash
# List your library with reading progress and duration
xteink books
xteink books --all --search "Christie"
xteink books --finished

# List books with bookmarks, or inspect one book's excerpts
xteink bookmarks
xteink bookmarks "Monte Cristo"

# Export to Markdown (Notion/Obsidian-ready) or JSON
xteink export --out reading-library.md
xteink export --split --out ./reading-vault
xteink export --format json --out reading-library.json
xteink export --book "Atlas Shrugged" --out atlas.md
```
