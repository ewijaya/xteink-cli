package cli

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/ewijaya/xteink-cli/internal/api"
	"github.com/ewijaya/xteink-cli/internal/output"
	"github.com/ewijaya/xteink-cli/internal/relay"
	"github.com/spf13/cobra"
)

func newSendCmd(app *App) *cobra.Command {
	var (
		targetURL   string
		textContent string
		title       string
		saveTo      string
		enableClean bool
		noClean     bool
		summary     bool
		wait        bool
		waitTimeout time.Duration
		dryRun      bool
	)

	cmd := &cobra.Command{
		Use:   "send [file...]",
		Short: "Send files, web links, or text notes to your XTEINK e-reader",
		Long: `Send content to your bound XTEINK device via XT-Cloud:

  # Send one or more files (EPUB, TXT, XTCZ, PNG/JPG, TTF/XTSF, XTAPP)
  xteink send ./book.epub
  xteink send ./wallpaper.png --to /Pushed Images

  # Extract and send a web article
  xteink send --url https://example.com/essay
  xteink send --url https://example.com/essay --summary

  # Send text notes or pipe from stdin
  xteink send --text "Remember to read chapter 4" --title "Reading Note"
  pbpaste | xteink send --text - --title "Clipboard"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			modes := 0
			if len(args) > 0 {
				modes++
			}
			if targetURL != "" {
				modes++
			}
			if cmd.Flags().Changed("text") {
				modes++
			}
			if modes == 0 {
				return output.NewError(output.ExitUsage, "missing_input", "provide file path(s), --url <URL>, or --text <TEXT|->", nil)
			}
			if modes > 1 {
				return output.NewError(output.ExitUsage, "conflicting_inputs", "choose only one of: file arguments, --url, or --text", nil)
			}

			timeout := 2 * time.Minute
			if wait && waitTimeout > timeout {
				timeout = waitTimeout + 30*time.Second
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
			defer cancel()

			// Scoped relay mode (headless assistant -> VPS relay or Cloudflare Worker).
			relayClient, rErr := app.loadRelayClient()
			if rErr != nil {
				return rErr
			}
			if relayClient != nil {
				if cmd.Flags().Changed("text") {
					return output.NewError(output.ExitUsage, "unsupported_in_relay_mode", "scoped relay allows only file (.epub/.txt/.xtcz) and --url sends", nil)
				}
				if dryRun {
					return output.NewError(output.ExitUsage, "unsupported_in_relay_mode", "--dry-run is not supported in --relay mode", nil)
				}
				var relayResults []*relay.SafePushResponse
				if targetURL != "" {
					if err := relay.ValidatePublicHTTPURL(targetURL); err != nil {
						return output.NewError(output.ExitUsage, "invalid_url", err.Error(), err)
					}
					clean := enableClean && !noClean
					res, err := relayClient.SendURL(ctx, targetURL, saveTo, clean, summary)
					if err != nil {
						return mapError(err)
					}
					relayResults = append(relayResults, res)
				} else {
					for _, path := range args {
						res, err := relayClient.SendFile(ctx, path, saveTo)
						if err != nil {
							return mapError(err)
						}
						relayResults = append(relayResults, res)
					}
				}
				if app.JSON {
					if len(relayResults) == 1 {
						return output.WriteJSON(app.Stdout, relayResults[0])
					}
					return output.WriteJSON(app.Stdout, map[string]any{"results": relayResults, "count": len(relayResults)})
				}
				for _, r := range relayResults {
					fmt.Fprintf(app.Stdout, "Queued via relay (%s) -> %s: %s (task_id=%s)\n",
						r.Status, r.DeviceID, r.SavePath, r.TaskID)
				}
				return nil
			}

			cfg, creds, client, _, err := app.loadConfigAndClient(true)
			if err != nil {
				return err
			}
			dev, err := app.resolveDevice(ctx, cfg, creds, client, app.Device)
			if err != nil {
				return err
			}

			var results []*api.PushResult

			switch {
			case targetURL != "":
				u, uErr := url.ParseRequestURI(strings.TrimSpace(targetURL))
				if uErr != nil || (u.Scheme != "http" && u.Scheme != "https") {
					return output.NewError(output.ExitUsage, "invalid_url", fmt.Sprintf("invalid http(s) URL: %q", targetURL), uErr)
				}
				clean := enableClean && !noClean
				if dryRun {
					sp := saveTo
					if sp == "" {
						sp = "/Pushed Books/Web_" + time.Now().Format("2006-01-02")
					}
					results = append(results, &api.PushResult{
						Kind:       "url",
						DeviceID:   dev.CanonicalID(),
						DeviceName: dev.DisplayName(),
						SavePath:   sp,
						DryRun:     true,
						Status:     "dry_run",
					})
				} else {
					var res *api.PushResult
					if err := app.withAutoRelogin(ctx, client, creds, func() error {
						var pErr error
						res, pErr = client.PushURL(ctx, dev, targetURL, saveTo, clean, summary)
						return pErr
					}); err != nil {
						return mapError(err)
					}
					results = append(results, res)
				}

			case cmd.Flags().Changed("text"):
				body := textContent
				if body == "-" {
					raw, rErr := io.ReadAll(io.LimitReader(app.Stdin, 20<<20))
					if rErr != nil {
						return output.NewError(output.ExitError, "stdin_read_failed", rErr.Error(), rErr)
					}
					body = string(raw)
				}
				body = strings.TrimSpace(body)
				if body == "" {
					return output.NewError(output.ExitUsage, "empty_text", "text content cannot be empty", nil)
				}
				fname := api.BuildTextFilename(title, time.Now())
				var res *api.PushResult
				if err := app.withAutoRelogin(ctx, client, creds, func() error {
					var pErr error
					res, pErr = client.PushBytes(ctx, api.PushBytesOptions{
						Device:      dev,
						Filename:    fname,
						Data:        []byte(body),
						Kind:        "text",
						OverrideTo:  saveTo,
						DryRun:      dryRun,
						ContentType: "text/plain",
						Prefix:      "uploads/book",
					})
					return pErr
				}); err != nil {
					return mapError(err)
				}
				results = append(results, res)

			default:
				for _, path := range args {
					var res *api.PushResult
					if err := app.withAutoRelogin(ctx, client, creds, func() error {
						var pErr error
						res, pErr = client.PushFile(ctx, dev, path, saveTo, dryRun)
						return pErr
					}); err != nil {
						return mapError(err)
					}
					results = append(results, res)
				}
			}

			if wait && !dryRun {
				for _, res := range results {
					if res.TaskID == "" {
						continue
					}
					finalTask, wErr := waitForTask(ctx, client, dev, res.TaskID, 3*time.Second, waitTimeout)
					if wErr != nil {
						return mapError(wErr)
					}
					if finalTask != nil {
						res.Status = finalTask.Status
						res.Task = finalTask
					}
				}
			}

			if app.JSON {
				if len(results) == 1 {
					return output.WriteJSON(app.Stdout, results[0])
				}
				return output.WriteJSON(app.Stdout, map[string]any{"results": results, "count": len(results)})
			}

			for _, r := range results {
				if r.DryRun {
					fmt.Fprintf(app.Stdout, "[dry-run] %s -> %s (%s) path=%s size=%d md5=%s\n",
						r.Kind, r.DeviceName, r.DeviceID, r.SavePath, r.FileSize, r.FileMD5)
					continue
				}
				extra := ""
				if r.InstantUpload {
					extra = " [instant]"
				}
				if r.TaskID != "" {
					fmt.Fprintf(app.Stdout, "Queued (%s)%s -> %s: %s (task_id=%s)\n",
						r.Status, extra, r.DeviceName, r.SavePath, r.TaskID)
				} else {
					fmt.Fprintf(app.Stdout, "Queued (%s)%s -> %s: %s\n",
						r.Status, extra, r.DeviceName, r.SavePath)
				}
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&targetURL, "url", "", "Web page URL to extract and send")
	cmd.Flags().StringVar(&textContent, "text", "", "Plain text note to send (use '-' to read from stdin)")
	cmd.Flags().StringVar(&title, "title", "", "Optional title for --text filename")
	cmd.Flags().StringVar(&saveTo, "to", "", "Destination folder or path on device (default auto-routed by type)")
	cmd.Flags().BoolVar(&enableClean, "clean", true, "Clean web article text when using --url")
	cmd.Flags().BoolVar(&noClean, "no-clean", false, "Disable web article text cleaning when using --url")
	cmd.Flags().BoolVar(&summary, "summary", false, "Include AI summary when using --url")
	cmd.Flags().BoolVar(&wait, "wait", false, "Wait until the cloud task finishes (done/failed/cancelled)")
	cmd.Flags().DurationVar(&waitTimeout, "wait-timeout", 5*time.Minute, "Maximum time to wait when --wait is set")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Validate input, compute MD5, and print target save_path without uploading")
	return cmd
}
