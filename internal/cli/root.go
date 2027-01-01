package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/ewijaya/xteink-cli/internal/api"
	"github.com/ewijaya/xteink-cli/internal/auth"
	"github.com/ewijaya/xteink-cli/internal/config"
	"github.com/ewijaya/xteink-cli/internal/output"
	"github.com/ewijaya/xteink-cli/internal/version"
	"github.com/spf13/cobra"
)

// App holds shared runtime options and IO streams for commands.
type App struct {
	JSON      bool
	Region    string
	BaseURL   string
	RelayURL  string
	Device    string
	Verbose   bool
	Stdin     io.Reader
	Stdout    io.Writer
	Stderr    io.Writer
	AuthStore *auth.Store
}

// Execute runs the root CLI and returns a semantic process exit code.
func Execute(args []string) int {
	app := &App{
		Stdin:     os.Stdin,
		Stdout:    os.Stdout,
		Stderr:    os.Stderr,
		AuthStore: auth.NewStore(),
	}
	cmd := NewRootCmd(app)
	cmd.SetArgs(args)
	cmd.SetOut(app.Stdout)
	cmd.SetErr(app.Stderr)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true

	if err := cmd.Execute(); err != nil {
		return output.WriteError(app.Stdout, app.Stderr, app.JSON, mapError(err))
	}
	return output.ExitOK
}

// NewRootCmd constructs the cobra command tree.
func NewRootCmd(app *App) *cobra.Command {
	root := &cobra.Command{
		Use:   "xteink",
		Short: "Unofficial XTEINK XT-Cloud CLI and MCP server for you and your AI agents",
		Long: `xteink is an unofficial command-line tool and MCP server for XTEINK XT-Cloud.

Send e-books, images, fonts, web links, and notes to your XTEINK e-reader
(X3, X4, X4Pro, etc.), inspect cloud delivery tasks, and integrate with
Claude Code, Codex, and other AI agents.`,
	}

	root.PersistentFlags().BoolVar(&app.JSON, "json", false, "Output machine-readable JSON envelope {ok, data, error}")
	root.PersistentFlags().StringVar(&app.Region, "region", "", "API region override: cc (overseas) or cn (China)")
	root.PersistentFlags().StringVar(&app.BaseURL, "base-url", "", "Custom XT-Cloud API base URL override")
	root.PersistentFlags().StringVar(&app.RelayURL, "relay", "", "Scoped headless relay base URL (uses scoped relay token instead of XT-Cloud credentials)")
	root.PersistentFlags().StringVarP(&app.Device, "device", "d", "", "Target device ID, name, or alias")
	root.PersistentFlags().BoolVarP(&app.Verbose, "verbose", "v", false, "Log HTTP requests to stderr (tokens redacted)")

	// `xteink --version` prints the same line as `xteink version`. Only the long
	// form exists because -v is --verbose.
	root.Version = version.Full()
	root.SetVersionTemplate("xteink {{.Version}}\n")

	root.AddCommand(
		newLoginCmd(app),
		newLogoutCmd(app),
		newWhoAmICmd(app),
		newDoctorCmd(app),
		newDevicesCmd(app),
		newSendCmd(app),
		newTasksCmd(app),
		newBooksCmd(app),
		newBookmarksCmd(app),
		newExportCmd(app),
		newWallpaperCmd(app),
		newTUICmd(app),
		newRelayCmd(app),
		newMCPCmd(app),
		newVersionCmd(app),
	)

	return root
}

func newVersionCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print xteink-cli version information",
		RunE: func(cmd *cobra.Command, args []string) error {
			info := map[string]string{
				"version": version.Version,
				"commit":  version.Commit,
				"date":    version.Date,
			}
			if app.JSON {
				return output.WriteJSON(app.Stdout, info)
			}
			fmt.Fprintf(app.Stdout, "xteink %s\n", version.Full())
			return nil
		},
	}
}

func (a *App) loadConfigAndClient(requireAuth bool) (*config.Config, *auth.Credentials, *api.Client, string, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, nil, "", output.NewError(output.ExitError, "config_error", err.Error(), err)
	}
	creds, err := a.AuthStore.Load()
	if err != nil {
		return nil, nil, nil, "", output.NewError(output.ExitError, "auth_store_error", err.Error(), err)
	}

	regionOverride := a.Region
	if regionOverride == "" && creds != nil && creds.Region != "" {
		regionOverride = creds.Region
	}
	baseURL, region, err := config.EffectiveBaseURL(regionOverride, a.BaseURL, cfg)
	if err != nil {
		return nil, nil, nil, "", output.NewError(output.ExitUsage, "invalid_region", err.Error(), err)
	}

	token := ""
	if creds != nil {
		token = creds.AccessToken
	}
	if requireAuth && token == "" {
		return nil, nil, nil, "", output.NewError(
			output.ExitAuth,
			"not_authenticated",
			"not logged in; run `xteink login` in a terminal (or set XTEINK_TOKEN)",
			nil,
		)
	}

	client := api.NewClient(baseURL, token)
	client.Verbose = a.Verbose
	client.LogWriter = a.Stderr
	return cfg, creds, client, region, nil
}

// withAutoRelogin runs fn and, if it fails with HTTP 401 and the user opted into
// --remember credentials, silently re-authenticates once and retries.
func (a *App) withAutoRelogin(ctx context.Context, client *api.Client, creds *auth.Credentials, fn func() error) error {
	err := fn()
	if err == nil || !api.IsUnauthorized(err) {
		return err
	}
	if creds == nil || creds.Username == "" || creds.Password == "" || creds.Backend == "env" {
		return output.NewError(
			output.ExitAuth,
			"auth_expired",
			"XT-Cloud session expired or unauthorized; run `xteink login` to re-authenticate",
			err,
		)
	}
	loginResp, lErr := client.Login(ctx, creds.Username, creds.Password)
	if lErr != nil {
		return output.NewError(
			output.ExitAuth,
			"auth_expired",
			fmt.Sprintf("session expired and automatic re-login failed: %v; run `xteink login`", lErr),
			lErr,
		)
	}
	creds.AccessToken = loginResp.EffectiveToken()
	if loginResp.RefreshToken != "" {
		creds.RefreshToken = loginResp.RefreshToken
	}
	client.Token = creds.AccessToken
	_, _ = a.AuthStore.Save(creds)
	return fn()
}

// resolveDevice picks a single target device from selector, default config, or the sole bound device.
func (a *App) resolveDevice(ctx context.Context, cfg *config.Config, creds *auth.Credentials, client *api.Client, selector string) (*api.Device, error) {
	var devices []api.Device
	err := a.withAutoRelogin(ctx, client, creds, func() error {
		var lErr error
		devices, lErr = client.ListDevices(ctx)
		return lErr
	})
	if err != nil {
		return nil, mapError(err)
	}
	if len(devices) == 0 {
		return nil, output.NewError(
			output.ExitNotFound,
			"no_devices",
			"no XTEINK devices are bound to this account; bind a device in XT-Cloud first",
			nil,
		)
	}

	query := strings.TrimSpace(selector)
	if query == "" {
		query = strings.TrimSpace(a.Device)
	}
	if query == "" && cfg != nil {
		query = strings.TrimSpace(cfg.DefaultDevice)
	}

	if query == "" {
		if len(devices) == 1 {
			d := devices[0]
			return &d, nil
		}
		var names []string
		for _, d := range devices {
			names = append(names, fmt.Sprintf("%s (%s)", d.DisplayName(), d.CanonicalID()))
		}
		return nil, output.NewError(
			output.ExitNotFound,
			"ambiguous_device",
			fmt.Sprintf("multiple devices bound (%s); specify --device or set a default with `xteink devices use <id>`", strings.Join(names, ", ")),
			nil,
		)
	}

	// Expand alias if configured.
	if cfg != nil && cfg.DeviceAliases != nil {
		if mapped, ok := cfg.DeviceAliases[query]; ok && mapped != "" {
			query = mapped
		}
	}

	for i := range devices {
		d := &devices[i]
		if d.DeviceID == query || d.ID == query {
			return d, nil
		}
	}
	lower := strings.ToLower(query)
	var matches []*api.Device
	for i := range devices {
		d := &devices[i]
		if strings.EqualFold(d.DisplayName(), query) ||
			strings.EqualFold(d.ModelName, query) ||
			strings.Contains(strings.ToLower(d.DisplayName()), lower) ||
			strings.Contains(strings.ToLower(d.CanonicalID()), lower) {
			matches = append(matches, d)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return nil, output.NewError(
			output.ExitNotFound,
			"ambiguous_device",
			fmt.Sprintf("device selector %q matched %d devices; pass the exact device_id", query, len(matches)),
			nil,
		)
	}
	return nil, output.NewError(
		output.ExitNotFound,
		"device_not_found",
		fmt.Sprintf("device %q not found; run `xteink devices` to see bound devices", query),
		nil,
	)
}

func mapError(err error) error {
	if err == nil {
		return nil
	}
	var cliErr *output.CLIError
	if errors.As(err, &cliErr) {
		return cliErr
	}
	if errors.Is(err, auth.ErrSecureStorageUnavailable) {
		return output.NewError(output.ExitAuth, "secure_storage_unavailable", err.Error(), err)
	}
	var apiErr *api.APIError
	if errors.As(err, &apiErr) {
		exitCode := output.ExitUpstream
		switch apiErr.Code {
		case "auth_expired", "auth_failed", "forbidden",
			"relay_token_missing", "relay_token_invalid", "relay_token_revoked",
			"relay_token_expired", "upstream_auth_expired", "device_mismatch",
			"insufficient_scope", "disallowed_extension":
			exitCode = output.ExitAuth
		case "not_found", "task_not_found":
			exitCode = output.ExitNotFound
		}
		return output.NewError(exitCode, apiErr.Code, apiErr.Error(), apiErr)
	}
	msg := err.Error()
	if strings.Contains(msg, "unknown command") || strings.Contains(msg, "unknown flag") || strings.Contains(msg, "accepts ") || strings.Contains(msg, "required flag") {
		return output.NewError(output.ExitUsage, "invalid_usage", msg, err)
	}
	return output.NewError(output.ExitError, "error", msg, err)
}

func formatTimeShort(v any) string {
	switch t := v.(type) {
	case nil:
		return "-"
	case string:
		if t == "" {
			return "-"
		}
		if parsed, err := time.Parse(time.RFC3339Nano, t); err == nil {
			return parsed.Local().Format("2006-01-02 15:04")
		}
		if parsed, err := time.Parse("2006-01-02T15:04:05.999999", t); err == nil {
			return parsed.Format("2006-01-02 15:04")
		}
		return t
	case float64:
		if t > 0 {
			return time.Unix(int64(t), 0).Local().Format("2006-01-02 15:04")
		}
		return "-"
	default:
		return fmt.Sprintf("%v", v)
	}
}
