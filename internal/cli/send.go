package cli

import (
	"context"
	"errors"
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
		itemTimeout time.Duration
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

			if itemTimeout <= 0 {
				return output.NewError(output.ExitUsage, "invalid_timeout", "--timeout must be greater than zero", nil)
			}
			// Each file, URL, or note gets its own --timeout; device lookup and
			// --wait polling have their own budgets.
			baseCtx := cmd.Context()
			ctx, cancel := context.WithTimeout(baseCtx, time.Minute)
			defer cancel()
			var failures []sendFailure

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
					if err := sendOne(baseCtx, itemTimeout, func(ictx context.Context) error {
						res, sErr := relayClient.SendURL(ictx, targetURL, saveTo, clean, summary)
						if sErr == nil {
							relayResults = append(relayResults, res)
						}
						return sErr
					}); err != nil {
						return err
					}
				} else {
					var err error
					failures, err = sendEach(baseCtx, args, itemTimeout, func(ictx context.Context, path string) error {
						res, sErr := relayClient.SendFile(ictx, path, saveTo)
						if sErr == nil {
							relayResults = append(relayResults, res)
						}
						return sErr
					})
					if err != nil {
						return err
					}
				}
				if len(failures) > 0 {
					return reportSendFailures(app, relayResults, failures, len(args))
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
					if err := sendOne(baseCtx, itemTimeout, func(ictx context.Context) error {
						return app.withAutoRelogin(ictx, client, creds, func() error {
							var pErr error
							res, pErr = client.PushURL(ictx, dev, targetURL, saveTo, clean, summary)
							return pErr
						})
					}); err != nil {
						return err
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
				if err := sendOne(baseCtx, itemTimeout, func(ictx context.Context) error {
					return app.withAutoRelogin(ictx, client, creds, func() error {
						var pErr error
						res, pErr = client.PushBytes(ictx, api.PushBytesOptions{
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
					})
				}); err != nil {
					return err
				}
				results = append(results, res)

			default:
				failures, err = sendEach(baseCtx, args, itemTimeout, func(ictx context.Context, path string) error {
					return app.withAutoRelogin(ictx, client, creds, func() error {
						res, pErr := client.PushFile(ictx, dev, path, saveTo, dryRun)
						if pErr == nil {
							results = append(results, res)
						}
						return pErr
					})
				})
				if err != nil {
					return err
				}
			}

			if wait && !dryRun {
				for _, res := range results {
					if res.TaskID == "" {
						continue
					}
					wctx, wcancel := context.WithTimeout(baseCtx, waitTimeout+30*time.Second)
					finalTask, wErr := waitForTask(wctx, client, dev, res.TaskID, 3*time.Second, waitTimeout)
					wcancel()
					if wErr != nil {
						return mapError(wErr)
					}
					if finalTask != nil {
						res.Status = finalTask.Status
						res.Task = finalTask
					}
				}
			}

			if len(failures) > 0 && app.JSON {
				return reportSendFailures(app, results, failures, len(args))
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
			if len(failures) > 0 {
				return reportSendFailures(app, results, failures, len(args))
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
	cmd.Flags().DurationVar(&itemTimeout, "timeout", 10*time.Minute, "Maximum time to upload and queue each file, URL, or note")
	return cmd
}

// sendFailure records one item of a multi-file send that did not go through.
type sendFailure struct {
	Path     string `json:"path"`
	Code     string `json:"code"`
	Message  string `json:"message"`
	exitCode int
}

// sendOne runs push under its own timeout and maps any error to a CLIError.
func sendOne(ctx context.Context, timeout time.Duration, push func(context.Context) error) error {
	itemCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := push(itemCtx)
	if err == nil {
		return nil
	}
	if errors.Is(itemCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		return output.NewError(output.ExitUpstream, "timeout",
			fmt.Sprintf("timed out after %s (raise --timeout for large files or slow connections)", timeout), err)
	}
	return mapError(err)
}

// sendEach sends every path, each under its own timeout, and keeps going when
// one fails. A single path fails exactly as before (returned error, no
// failures). After an auth error or cancellation the remaining paths are
// reported as skipped, since they would fail the same way.
func sendEach(ctx context.Context, paths []string, timeout time.Duration, push func(context.Context, string) error) ([]sendFailure, error) {
	var failures []sendFailure
	for i, path := range paths {
		err := sendOne(ctx, timeout, func(ictx context.Context) error { return push(ictx, path) })
		if err == nil {
			continue
		}
		if len(paths) == 1 {
			return nil, err
		}
		var cliErr *output.CLIError
		if !errors.As(err, &cliErr) {
			cliErr = output.NewError(output.ExitError, "error", err.Error(), err)
		}
		failures = append(failures, sendFailure{Path: path, Code: cliErr.Code, Message: cliErr.Message, exitCode: cliErr.ExitCode})
		if cliErr.ExitCode == output.ExitAuth || ctx.Err() != nil {
			for _, rest := range paths[i+1:] {
				failures = append(failures, sendFailure{
					Path:     rest,
					Code:     "skipped",
					Message:  "not attempted after earlier error: " + cliErr.Message,
					exitCode: cliErr.ExitCode,
				})
			}
			break
		}
	}
	return failures, nil
}

// reportSendFailures prints failed items (human mode) and returns an error whose
// JSON envelope carries both the items that were queued and the ones that failed.
// The exit code is the first failure's, so auth and upstream errors keep theirs.
func reportSendFailures[T any](app *App, results []T, failures []sendFailure, total int) error {
	if !app.JSON {
		for _, f := range failures {
			fmt.Fprintf(app.Stderr, "Failed (%s): %s: %s\n", f.Code, f.Path, f.Message)
		}
	}
	code := "partial_failure"
	if len(results) == 0 {
		code = "send_failed"
	}
	return &output.CLIError{
		Code:     code,
		Message:  fmt.Sprintf("%d of %d files failed; %d queued", len(failures), total, len(results)),
		ExitCode: failures[0].exitCode,
		Data: map[string]any{
			"results":  results,
			"count":    len(results),
			"failures": failures,
			"failed":   len(failures),
		},
	}
}
