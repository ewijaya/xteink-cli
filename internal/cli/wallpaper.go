package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ewijaya/xteink-cli/internal/api"
	"github.com/ewijaya/xteink-cli/internal/output"
	"github.com/ewijaya/xteink-cli/internal/wallpaper"
	"github.com/spf13/cobra"
)

func newWallpaperCmd(app *App) *cobra.Command {
	var (
		outPath    string
		format     string
		preset     string
		width      int
		height     int
		fit        string
		bg         string
		rotate     int
		brightness float64
		contrast   float64
		gamma      float64
		sharpen    float64
		dither     float64
		ditherAlgo string
		invert     bool
		threshold  int
		previewOut string
		sendNow    bool
		saveTo     string
		dryRun     bool
	)

	cmd := &cobra.Command{
		Use:     "wallpaper <image-file>",
		Aliases: []string{"wall", "img"},
		Short:   "Prepare e-ink optimized wallpapers (.xth/.xtg/.png/.bmp) and optionally push to your device",
		Long: `Resize, crop, tone-adjust, dither, and encode any PNG/JPEG/GIF/BMP/WebP image for your XTEINK e-reader.

Generates native XTEINK 4-level grayscale (.xth) or 1-bit (.xtg) files byte-compatible with XT-Cloud,
or standard .png/.bmp/.jpg images. Works offline unless --send is passed.

Examples:
  xteink wallpaper ./photo.jpg
  xteink wallpaper ./photo.jpg --format xth --dither-algo atkinson --preview ./preview.png
  xteink wallpaper ./photo.png --send --to "/Pushed Images"
  xteink wallpaper ./art.webp --preset x3 --fit contain --bg black --out ./x3-wall.xth`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			inputPath := args[0]

			// Determine output format from --format or --out extension.
			effFormat := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), "."))
			if effFormat == "" && outPath != "" {
				effFormat = strings.ToLower(strings.TrimPrefix(filepath.Ext(outPath), "."))
			}
			if effFormat == "" {
				effFormat = "xth"
			}
			if effFormat == "jpeg" {
				effFormat = "jpg"
			}

			// Resolve target resolution: explicit --width/--height > --preset > bound device (if --send) > X4Pro default 480x800.
			targetW, targetH := width, height
			if (targetW == 0 || targetH == 0) && preset != "" {
				pw, ph, pErr := wallpaper.PresetResolution(preset)
				if pErr != nil {
					return output.NewError(output.ExitUsage, "invalid_preset", pErr.Error(), pErr)
				}
				if targetW == 0 {
					targetW = pw
				}
				if targetH == 0 {
					targetH = ph
				}
			}

			ctx, cancel := context.WithTimeout(cmd.Context(), 90*time.Second)
			defer cancel()

			var (
				dev    *api.Device
				client *api.Client
				creds  = app.AuthStore
			)
			_ = creds

			var (
				loadedCreds interface{}
				cfgDevice   *api.Device
			)
			_ = loadedCreds

			if sendNow {
				cfg, cCreds, cClient, _, err := app.loadConfigAndClient(true)
				if err != nil {
					return err
				}
				client = cClient
				d, err := app.resolveDevice(ctx, cfg, cCreds, cClient, app.Device)
				if err != nil {
					return err
				}
				dev = d
				cfgDevice = d
				if targetW == 0 && d.ScreenWidth > 0 {
					targetW = d.ScreenWidth
				}
				if targetH == 0 && d.ScreenHeight > 0 {
					targetH = d.ScreenHeight
				}
			}

			if targetW == 0 {
				targetW = 480
			}
			if targetH == 0 {
				targetH = 800
			}

			opts := wallpaper.DefaultOptions()
			opts.Width = targetW
			opts.Height = targetH
			opts.Format = effFormat
			opts.Fit = fit
			opts.Background = bg
			opts.Rotate = rotate
			opts.Brightness = brightness
			opts.Contrast = contrast
			opts.Gamma = gamma
			opts.Sharpen = sharpen
			opts.Dither = dither
			opts.DitherAlgo = ditherAlgo
			opts.Invert = invert
			opts.Threshold = threshold

			res, err := wallpaper.PrepareFile(inputPath, opts)
			if err != nil {
				return output.NewError(output.ExitError, "wallpaper_prep_failed", err.Error(), err)
			}

			// Default output filename next to input unless --send is set without --out.
			writtenPath := strings.TrimSpace(outPath)
			if writtenPath == "" && !sendNow {
				base := strings.TrimSuffix(filepath.Base(inputPath), filepath.Ext(inputPath))
				writtenPath = filepath.Join(filepath.Dir(inputPath), fmt.Sprintf("%s_%dx%d.%s", base, res.Width, res.Height, res.Format))
			}

			if writtenPath != "" {
				if dir := filepath.Dir(writtenPath); dir != "" && dir != "." {
					if err := os.MkdirAll(dir, 0o755); err != nil {
						return output.NewError(output.ExitError, "mkdir_failed", err.Error(), err)
					}
				}
				if err := os.WriteFile(writtenPath, res.Data, 0o644); err != nil {
					return output.NewError(output.ExitError, "write_failed", err.Error(), err)
				}
			}

			if strings.TrimSpace(previewOut) != "" {
				if dir := filepath.Dir(previewOut); dir != "" && dir != "." {
					if err := os.MkdirAll(dir, 0o755); err != nil {
						return output.NewError(output.ExitError, "mkdir_failed", err.Error(), err)
					}
				}
				if err := os.WriteFile(previewOut, res.PreviewPNG, 0o644); err != nil {
					return output.NewError(output.ExitError, "preview_write_failed", err.Error(), err)
				}
			}

			var pushRes *api.PushResult
			if sendNow && dev != nil && client != nil {
				pushName := writtenPath
				if pushName == "" {
					base := strings.TrimSuffix(filepath.Base(inputPath), filepath.Ext(inputPath))
					pushName = fmt.Sprintf("%s_%dx%d.%s", base, res.Width, res.Height, res.Format)
				}
				_, cCreds, _, _, _ := app.loadConfigAndClient(true)
				if err := app.withAutoRelogin(ctx, client, cCreds, func() error {
					var pErr error
					pushRes, pErr = client.PushBytes(ctx, api.PushBytesOptions{
						Device:     cfgDevice,
						Filename:   filepath.Base(pushName),
						Data:       res.Data,
						Kind:       "file",
						OverrideTo: saveTo,
						DryRun:     dryRun,
					})
					return pErr
				}); err != nil {
					return mapError(err)
				}
			}

			summary := map[string]any{
				"input":       inputPath,
				"output":      writtenPath,
				"preview":     previewOut,
				"format":      res.Format,
				"width":       res.Width,
				"height":      res.Height,
				"bytes":       len(res.Data),
				"fit":         opts.Fit,
				"dither_algo": opts.DitherAlgo,
				"dither":      opts.Dither,
				"push":        pushRes,
			}

			if app.JSON {
				return output.WriteJSON(app.Stdout, summary)
			}
			if writtenPath != "" {
				fmt.Fprintf(app.Stdout, "Prepared %s wallpaper (%dx%d, %d bytes) -> %s\n",
					strings.ToUpper(res.Format), res.Width, res.Height, len(res.Data), writtenPath)
			} else {
				fmt.Fprintf(app.Stdout, "Prepared %s wallpaper (%dx%d, %d bytes)\n",
					strings.ToUpper(res.Format), res.Width, res.Height, len(res.Data))
			}
			if previewOut != "" {
				fmt.Fprintf(app.Stdout, "Preview PNG -> %s\n", previewOut)
			}
			if pushRes != nil {
				if pushRes.DryRun {
					fmt.Fprintf(app.Stdout, "[dry-run] push -> %s (%s) path=%s\n", pushRes.DeviceName, pushRes.DeviceID, pushRes.SavePath)
				} else {
					fmt.Fprintf(app.Stdout, "Queued (%s) -> %s: %s (task_id=%s)\n", pushRes.Status, pushRes.DeviceName, pushRes.SavePath, pushRes.TaskID)
				}
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&outPath, "out", "o", "", "Output file path (default: <input>_<W>x<H>.<format>)")
	cmd.Flags().StringVarP(&format, "format", "f", "", "Output format: xth (4-level e-ink), xtg (1-bit), png, bmp, jpg (default xth)")
	cmd.Flags().StringVar(&preset, "preset", "", "Device preset: x4pro (480x800), x4 (480x800), x3 (528x792)")
	cmd.Flags().IntVar(&width, "width", 0, "Target width in pixels (overrides preset/device)")
	cmd.Flags().IntVar(&height, "height", 0, "Target height in pixels (overrides preset/device)")
	cmd.Flags().StringVar(&fit, "fit", "cover", "Resize mode: cover (center-crop), contain (letterbox), stretch")
	cmd.Flags().StringVar(&bg, "bg", "white", "Letterbox background color for --fit contain: white or black")
	cmd.Flags().IntVar(&rotate, "rotate", 0, "Rotate clockwise before resizing: 0, 90, 180, 270")
	cmd.Flags().Float64Var(&brightness, "brightness", 0, "Brightness adjustment (-100..100)")
	cmd.Flags().Float64Var(&contrast, "contrast", 0, "Contrast adjustment (-100..100)")
	cmd.Flags().Float64Var(&gamma, "gamma", 1.0, "Gamma curve (>0, default 1.0)")
	cmd.Flags().Float64Var(&sharpen, "sharpen", 0, "Sharpen intensity (0..100)")
	cmd.Flags().Float64Var(&dither, "dither", 50, "Dither error-diffusion strength (0..100)")
	cmd.Flags().StringVar(&ditherAlgo, "dither-algo", "floyd", "Dithering algorithm: floyd (XT-Cloud default) or atkinson")
	cmd.Flags().BoolVar(&invert, "invert", false, "Invert grayscale tones")
	cmd.Flags().IntVar(&threshold, "threshold", 128, "1-bit black/white threshold for XTG (0..255)")
	cmd.Flags().StringVar(&previewOut, "preview", "", "Also save a visual grayscale PNG preview to this path")
	cmd.Flags().BoolVar(&sendNow, "send", false, "Upload and push the prepared wallpaper directly to your XTEINK device")
	cmd.Flags().StringVar(&saveTo, "to", "", "Destination folder/path on device when --send is set (default /Pushed Images)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "With --send, preview upload target without sending")
	return cmd
}
