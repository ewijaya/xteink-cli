package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/ewijaya/xteink-cli/internal/auth"
	"github.com/ewijaya/xteink-cli/internal/output"
	"github.com/ewijaya/xteink-cli/internal/relay"
	"github.com/spf13/cobra"
)

func newRelayCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "relay",
		Short: "Run or authenticate with a scoped headless relay (for VPS + Cloudflare Tunnel or Cloudflare Workers)",
		Long: `Manage a strictly scoped headless relay so cloud AI assistants (ChatGPT Dots, Claude Duet, etc.)
can send EPUBs/URLs to one pinned XTEINK reader and check delivery status without ever seeing your XT-Cloud credentials.

Server host (private VPS / Pi):
  xteink login
  xteink relay token create --name duet --device <device-id> --ttl 720h
  xteink relay serve --device <device-id>

Assistant host (using only the scoped relay token):
  xteink relay login --url https://xteink.example.com --token -
  xteink send ./book.epub --relay https://xteink.example.com
  xteink tasks --relay https://xteink.example.com`,
	}

	cmd.AddCommand(
		newRelayServeCmd(app),
		newRelayTokenCmd(app),
		newRelayLoginCmd(app),
		newRelayLogoutCmd(app),
	)
	return cmd
}

func newRelayServeCmd(app *App) *cobra.Command {
	var (
		listenAddr string
		deviceSel  string
		allowExt   string
		maxMB      int64
		rpm        int
	)

	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the localhost scoped HTTP + Remote MCP (/mcp) relay on your always-on host",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), 20*time.Second)
			cfg, creds, client, _, err := app.loadConfigAndClient(true)
			if err != nil {
				cancel()
				return err
			}
			sel := strings.TrimSpace(deviceSel)
			if sel == "" {
				sel = app.Device
			}
			dev, err := app.resolveDevice(ctx, cfg, creds, client, sel)
			cancel()
			if err != nil {
				return err
			}

			tokPath, err := relay.DefaultTokenStorePath()
			if err != nil {
				return output.NewError(output.ExitError, "config_error", err.Error(), err)
			}
			tokenStore := relay.NewTokenStore(tokPath)

			var exts []string
			for _, part := range strings.Split(allowExt, ",") {
				if e := strings.TrimSpace(part); e != "" {
					exts = append(exts, e)
				}
			}

			srv, err := relay.NewServer(relay.Config{
				PinnedDevice:      dev,
				Tokens:            tokenStore,
				Upstream:          client,
				AllowedExtensions: exts,
				MaxUploadBytes:    maxMB << 20,
				RequestsPerMinute: rpm,
				LogWriter:         app.Stderr,
			})
			if err != nil {
				return output.NewError(output.ExitUsage, "relay_config_error", err.Error(), err)
			}

			httpServer := &http.Server{
				Addr:              listenAddr,
				Handler:           srv,
				ReadHeaderTimeout: 10 * time.Second,
			}

			errCh := make(chan error, 1)
			go func() {
				fmt.Fprintf(app.Stderr, "xteink relay listening on http://%s (pinned device: %s [%s], extensions: %s)\n",
					listenAddr, dev.DisplayName(), dev.CanonicalID(), strings.Join(exts, ","))
				fmt.Fprintf(app.Stderr, "Endpoints: POST /v1/send/file, POST /v1/send/url, GET /v1/tasks, POST /mcp, GET /healthz\n")
				if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
					errCh <- err
				}
				close(errCh)
			}()

			sigCh := make(chan os.Signal, 1)
			signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
			defer signal.Stop(sigCh)

			select {
			case <-cmd.Context().Done():
			case <-sigCh:
			case err := <-errCh:
				if err != nil {
					return output.NewError(output.ExitError, "relay_listen_failed", err.Error(), err)
				}
				return nil
			}

			shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer shutCancel()
			_ = httpServer.Shutdown(shutCtx)
			return nil
		},
	}

	cmd.Flags().StringVar(&listenAddr, "listen", "127.0.0.1:18766", "Bind address (keep 127.0.0.1 behind Cloudflare Tunnel or reverse proxy)")
	cmd.Flags().StringVar(&deviceSel, "device", "", "Pin relay strictly to this device ID or name")
	cmd.Flags().StringVar(&allowExt, "allow-ext", "epub,txt,xtcz", "Comma-separated allowed file extensions")
	cmd.Flags().Int64Var(&maxMB, "max-mb", 50, "Maximum upload file size in MiB")
	cmd.Flags().IntVar(&rpm, "rpm", 20, "Maximum requests per minute per relay token")
	return cmd
}

func newRelayTokenCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "token",
		Short: "Create, list, or revoke scoped relay tokens (stored as SHA-256 hashes)",
	}

	var (
		name      string
		deviceID  string
		ttl       time.Duration
		readOnly  bool
		showHash  bool
	)
	createCmd := &cobra.Command{
		Use:   "create",
		Short: "Mint a new scoped relay token (raw token is printed once; only SHA-256 hash is stored)",
		RunE: func(cmd *cobra.Command, args []string) error {
			devID := strings.TrimSpace(deviceID)
			if devID == "" {
				devID = strings.TrimSpace(app.Device)
			}
			if devID == "" {
				cfg, _, _, _, err := app.loadConfigAndClient(false)
				if err == nil && cfg != nil {
					devID = strings.TrimSpace(cfg.DefaultDevice)
				}
			}
			if devID == "" {
				return output.NewError(output.ExitUsage, "missing_device", "specify --device <device_id> (or set a default device first)", nil)
			}

			tokPath, err := relay.DefaultTokenStorePath()
			if err != nil {
				return output.NewError(output.ExitError, "config_error", err.Error(), err)
			}
			store := relay.NewTokenStore(tokPath)

			scopes := []string{relay.ScopeSend, relay.ScopeTasksRead}
			if readOnly {
				scopes = []string{relay.ScopeTasksRead}
			}
			rawToken, rec, err := store.Create(name, devID, scopes, ttl, time.Now())
			if err != nil {
				return output.NewError(output.ExitUsage, "token_create_failed", err.Error(), err)
			}

			if app.JSON {
				// Never expose raw token in JSON mode unless explicitly used by an interactive terminal;
				// emit only metadata + sha256 (suitable for Cloudflare Worker RELAY_TOKEN_HASH).
				return output.WriteJSON(app.Stdout, map[string]any{
					"id":         rec.ID,
					"name":       rec.Name,
					"device_id":  rec.DeviceID,
					"scopes":     rec.Scopes,
					"expires_at": rec.ExpiresAt.Format(time.RFC3339),
					"sha256":     rec.SHA256,
					"note":       "Raw token omitted in --json mode to prevent secret leakage; run interactively in a terminal to copy the raw token once.",
				})
			}

			fmt.Fprintf(app.Stdout, "Created scoped relay token %s (%s)\n", rec.ID, rec.Name)
			fmt.Fprintf(app.Stdout, "Pinned Device: %s\n", rec.DeviceID)
			fmt.Fprintf(app.Stdout, "Scopes:        %s\n", strings.Join(rec.Scopes, ", "))
			fmt.Fprintf(app.Stdout, "Expires:       %s\n", rec.ExpiresAt.Format(time.RFC3339))
			if showHash {
				fmt.Fprintf(app.Stdout, "SHA-256 Hash:  %s\n", rec.SHA256)
			}
			fmt.Fprintln(app.Stderr, "\nCopy this token now (it will never be shown again; do not paste into chat):")
			fmt.Fprintln(app.Stdout, rawToken)
			return nil
		},
	}
	createCmd.Flags().StringVar(&name, "name", "assistant", "Human-readable token label (e.g. duet, dots)")
	createCmd.Flags().StringVar(&deviceID, "device", "", "Pin token to this hardware device_id")
	createCmd.Flags().DurationVar(&ttl, "ttl", 30*24*time.Hour, "Token lifetime (e.g. 720h)")
	createCmd.Flags().BoolVar(&readOnly, "read-only", false, "Grant only tasks:read scope (no send)")
	createCmd.Flags().BoolVar(&showHash, "show-hash", false, "Also print SHA-256 hash (for Cloudflare Worker RELAY_TOKEN_HASH)")

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List scoped relay tokens (metadata only; never shows raw tokens or hashes)",
		RunE: func(cmd *cobra.Command, args []string) error {
			tokPath, err := relay.DefaultTokenStorePath()
			if err != nil {
				return output.NewError(output.ExitError, "config_error", err.Error(), err)
			}
			list, err := relay.NewTokenStore(tokPath).List(time.Now())
			if err != nil {
				return output.NewError(output.ExitError, "token_list_failed", err.Error(), err)
			}
			if app.JSON {
				return output.WriteJSON(app.Stdout, map[string]any{"tokens": list, "count": len(list)})
			}
			if len(list) == 0 {
				fmt.Fprintln(app.Stdout, "No scoped relay tokens created.")
				return nil
			}
			tw := tabwriter.NewWriter(app.Stdout, 0, 2, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tNAME\tSTATUS\tDEVICE_ID\tSCOPES\tEXPIRES")
			for _, t := range list {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
					t.ID, t.Name, t.Status, t.DeviceID, strings.Join(t.Scopes, ","), t.ExpiresAt.Format("2006-01-02"))
			}
			return tw.Flush()
		},
	}

	revokeCmd := &cobra.Command{
		Use:   "revoke <token-id|name>",
		Short: "Immediately revoke a scoped relay token",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			tokPath, err := relay.DefaultTokenStorePath()
			if err != nil {
				return output.NewError(output.ExitError, "config_error", err.Error(), err)
			}
			sum, err := relay.NewTokenStore(tokPath).Revoke(args[0], time.Now())
			if err != nil {
				return output.NewError(output.ExitNotFound, "token_not_found", err.Error(), err)
			}
			if app.JSON {
				return output.WriteJSON(app.Stdout, sum)
			}
			fmt.Fprintf(app.Stdout, "Revoked relay token %s (%s)\n", sum.ID, sum.Name)
			return nil
		},
	}

	cmd.AddCommand(createCmd, lsCmd, revokeCmd)
	return cmd
}

func newRelayLoginCmd(app *App) *cobra.Command {
	var (
		relayURL  string
		tokenMode string
	)

	cmd := &cobra.Command{
		Use:   "login",
		Short: "Save a scoped relay token securely on an assistant host (OS keyring or managed secret store)",
		RunE: func(cmd *cobra.Command, args []string) error {
			u := strings.TrimRight(strings.TrimSpace(relayURL), "/")
			if u == "" {
				u = strings.TrimRight(strings.TrimSpace(app.RelayURL), "/")
			}
			if u == "" {
				u = strings.TrimRight(strings.TrimSpace(os.Getenv("XTEINK_RELAY_URL")), "/")
			}
			if u == "" {
				return output.NewError(output.ExitUsage, "missing_relay_url", "specify --url https://your-relay.example.com", nil)
			}
			if tokenMode != "" && tokenMode != "-" {
				return output.NewError(output.ExitUsage, "unsafe_token_flag", "pass `--token -` to read the relay token securely from prompt/stdin", nil)
			}
			tok, err := readSecret(app, "Scoped relay token: ", tokenMode == "")
			if err != nil {
				return err
			}
			tok = strings.TrimSpace(tok)
			if tok == "" {
				return output.NewError(output.ExitUsage, "empty_token", "relay token cannot be empty", nil)
			}

			rc := &auth.RelayCredentials{
				RelayURL:   u,
				RelayToken: tok,
			}
			backend, err := app.AuthStore.SaveRelay(rc)
			if err != nil {
				if errors.Is(err, auth.ErrSecureStorageUnavailable) {
					return output.NewError(output.ExitAuth, "secure_storage_unavailable", err.Error(), err)
				}
				return output.NewError(output.ExitError, "auth_save_failed", err.Error(), err)
			}
			if app.JSON {
				return output.WriteJSON(app.Stdout, map[string]any{
					"relay_authenticated": true,
					"relay_url":           u,
					"storage":             backend,
				})
			}
			fmt.Fprintf(app.Stdout, "Saved scoped relay token for %s to %s\n", u, backend)
			return nil
		},
	}

	cmd.Flags().StringVar(&relayURL, "url", "", "Scoped relay base URL (e.g. https://xteink.example.com)")
	cmd.Flags().StringVar(&tokenMode, "token", "-", "Pass '-' to read token securely from prompt/stdin")
	return cmd
}

func newRelayLogoutCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Remove the saved scoped relay token from secure storage",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.AuthStore.ClearRelay(); err != nil {
				return output.NewError(output.ExitError, "logout_failed", err.Error(), err)
			}
			if app.JSON {
				return output.WriteJSON(app.Stdout, map[string]any{"relay_logged_out": true})
			}
			fmt.Fprintln(app.Stdout, "Cleared local scoped relay token.")
			return nil
		},
	}
}

func (a *App) loadRelayClient() (*relay.Client, error) {
	rc, err := a.AuthStore.LoadRelay()
	if err != nil {
		return nil, output.NewError(output.ExitError, "auth_store_error", err.Error(), err)
	}
	u := strings.TrimRight(strings.TrimSpace(a.RelayURL), "/")
	if u == "" {
		u = strings.TrimRight(strings.TrimSpace(os.Getenv("XTEINK_RELAY_URL")), "/")
	}
	if u == "" && rc != nil {
		u = strings.TrimRight(strings.TrimSpace(rc.RelayURL), "/")
	}
	if u == "" {
		return nil, nil
	}
	if rc == nil || strings.TrimSpace(rc.RelayToken) == "" {
		return nil, output.NewError(
			output.ExitAuth,
			"relay_not_authenticated",
			"relay URL is configured but no scoped relay token is loaded; run `xteink relay login --url ... --token -` or inject XTEINK_RELAY_TOKEN",
			nil,
		)
	}
	c := relay.NewClient(u, rc.RelayToken)
	c.CFAccessClientID = rc.CFAccessClientID
	c.CFAccessClientSec = rc.CFAccessClientSec
	c.Verbose = a.Verbose
	c.LogWriter = a.Stderr
	return c, nil
}
