# Usage Guide

## Firmware Compatibility

`xteink-cli` works through **XT-Cloud**, so cloud delivery and library features (`send`, `tasks`, `devices`, `books`, `bookmarks`, `export`, `tui`, `mcp`, and the headless relay) require an XTEINK reader (`X3`, `X4`, `X4Pro`) running official stock **Licorice OS** bound to an XT-Cloud account.

Custom firmwares that do not connect to XT-Cloud (such as **CrossPoint** or **CrossInk**) are **not supported** for cloud sending or syncing. (Offline `xteink wallpaper` conversion without `--send` still works locally to produce `.xth`/`.xtg` files.)

## Authentication & Regions

`xteink-cli` supports both XT-Cloud regions:

- **Overseas (`cc`):** `https://api-prod.xteink.cc`
- **China (`cn`):** `https://api-prod.xteink.cn`

By default, `xteink login` uses `--region auto`, trying `cc` first and falling back to `cn`.

### Email / Phone + Password

```bash
xteink login
xteink login --email you@example.com --region cc
```

To allow silent re-login when your ~14-day JWT expires, opt into keychain password storage:

```bash
xteink login --remember
```

For headless/scripted login without exposing passwords in shell arguments:

```bash
printf '%s\n' "$XTEINK_PASSWORD" | xteink login --email you@example.com --password-stdin
```

### Google / Apple Sign-In Accounts

Accounts created exclusively via Google or Apple OAuth do not have an XT-Cloud password. Import your browser token instead:

1. Sign in at `https://xtcloud.xteink.com/device`.
2. Open DevTools Console and copy `localStorage.getItem('xt_token')`.
3. Run:
   ```bash
   xteink login --token -
   ```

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
