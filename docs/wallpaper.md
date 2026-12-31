# E-Ink Wallpaper & Image Prep (`xteink wallpaper`)

`xteink wallpaper` is a pure-Go image pipeline that prepares photos, covers, and artwork specifically for XTEINK monochrome e-ink screens — with zero external dependencies (`ffmpeg` / `ImageMagick` not required).

## Native XTEINK Formats

| Format | Depth | Description |
| --- | --- | --- |
| `.xth` *(default)* | 2-bit (4-level grayscale) | Native XTEINK 4-shade e-ink format (exact 22-byte header, FNV-1a 64-bit checksum, column-major bitplanes matching XT-Cloud's Image Maker). |
| `.xtg` | 1-bit (B&W) | Native XTEINK 1-bit monochrome format (exact 22-byte header, FNV-1a 64-bit checksum, row-major MSB-first packing). |
| `.png`, `.bmp`, `.jpg` | Grayscale | Standard image formats pre-sized and dithered to your reader's resolution. |

## Examples

```bash
# Convert a photo to X4Pro 480x800 4-level .xth (default)
xteink wallpaper ./mountain.jpg

# Use Atkinson dithering (crisp high-contrast e-ink look) + save a PNG preview
xteink wallpaper ./portrait.png --dither-algo atkinson --contrast 15 --preview ./preview.png

# Prepare and immediately push straight to your bound X4Pro
xteink wallpaper ./mountain.jpg --send

# Target X3 (528x792) with black letterbox bars
xteink wallpaper ./wide.webp --preset x3 --fit contain --bg black --out ./x3-wall.xth

# Generate 1-bit .xtg with custom threshold and sharpen
xteink wallpaper ./sketch.png --format xtg --threshold 140 --sharpen 25
```

## Key Flags

| Flag | Default | Description |
| --- | --- | --- |
| `-f, --format` | `xth` | `xth`, `xtg`, `png`, `bmp`, or `jpg` |
| `--preset` | auto / `x4pro` | `x4pro` (`480x800`), `x4` (`480x800`), `x3` (`528x792`) |
| `--width`, `--height` | device / `480x800` | Explicit pixel dimensions |
| `--fit` | `cover` | `cover` (center-crop), `contain` (letterbox), or `stretch` |
| `--bg` | `white` | Letterbox fill for `--fit contain` (`white` or `black`) |
| `--dither` | `50` | Error diffusion strength (`0`–`100`) |
| `--dither-algo` | `floyd` | `floyd` (Floyd-Steinberg) or `atkinson` |
| `--brightness`, `--contrast` | `0` | Tone adjustments (`-100`..`100`) |
| `--gamma` | `1.0` | Gamma curve |
| `--sharpen` | `0` | Laplacian sharpen strength (`0`..`100`) |
| `--rotate` | `0` | Clockwise rotation (`0`, `90`, `180`, `270`) |
| `--invert` | `false` | Invert grayscale tones |
| `--preview` | — | Save a visual PNG preview alongside `.xth`/`.xtg` |
| `--send` | `false` | Upload and queue directly to your bound device |
