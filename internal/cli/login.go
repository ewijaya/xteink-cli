package cli

import (
	"bufio"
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
	"github.com/ewijaya/xteink-cli/internal/i18n"
	"github.com/ewijaya/xteink-cli/internal/output"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func newLoginCmd(app *App) *cobra.Command {
	var (
		email         string
		regionFlag    string
		tokenMode     string
		passwordStdin bool
		remember      bool
	)

	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in to XTEINK XT-Cloud (email/password or browser token)",
		Long: `Sign in to XTEINK XT-Cloud and save your session locally (OS keyring or configured managed secret directory).

Email/password accounts:
  xteink login
  xteink login --email you@example.com
  printf '%s\n' "$PW" | xteink login --email you@example.com --password-stdin

Google/Apple OAuth accounts (no password):
  xteink login --token -
  (Sign in at https://xtcloud.xteink.com/device, or https://www.xteink.cn/device
   for China accounts, then copy localStorage.getItem('xt_token') from DevTools)`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), 45*time.Second)
			defer cancel()

			reqRegion := regionFlag
			if reqRegion == "" {
				reqRegion = app.Region
			}
			if reqRegion == "" {
				reqRegion = "auto"
			}
			normRegion, err := config.NormalizeRegion(reqRegion)
			if err != nil {
				return output.NewError(output.ExitUsage, "invalid_region", err.Error(), err)
			}

			regions := []string{normRegion}
			if normRegion == "auto" {
				regions = []string{config.RegionOverseas, config.RegionChina}
			}
			if app.BaseURL != "" {
				regions = []string{config.RegionOverseas}
			}

			// Path A: Direct browser token import (`--token -`).
			if tokenMode != "" {
				if tokenMode != "-" {
					return output.NewError(
						output.ExitUsage,
						"unsafe_token_flag",
						"pass `--token -` to read the token securely from prompt/stdin instead of command arguments",
						nil,
					)
				}
				if isInputTTY(app.Stdin) {
					fmt.Fprintln(app.Stderr, i18n.T("login.token_hint", portalHint(regions)))
				}
				tok, err := readSecret(app, i18n.T("login.prompt_token"), false)
				if err != nil {
					return err
				}
				tok = normalizePastedToken(tok)
				if tok == "" {
					return output.NewError(output.ExitUsage, "empty_token", "token cannot be empty", nil)
				}

				var (
					user          *api.User
					matchedRegion string
					matchedBase   string
					lastErr       error
				)
				for _, reg := range regions {
					base := app.BaseURL
					if base == "" {
						base, _ = config.BaseURLForRegion(reg)
					}
					c := api.NewClient(base, tok)
					c.Verbose = app.Verbose
					c.LogWriter = app.Stderr
					u, uErr := c.GetMe(ctx)
					if uErr == nil {
						user = u
						matchedRegion = reg
						matchedBase = base
						break
					}
					lastErr = uErr
				}
				if user == nil {
					return output.NewError(output.ExitAuth, "token_invalid", i18n.T("login.token_invalid", lastErr, portalHint(regions)), lastErr)
				}

				creds := &auth.Credentials{
					AccessToken: tok,
					Region:      matchedRegion,
				}
				return finishLogin(ctx, app, creds, user, matchedRegion, matchedBase)
			}

			// Path B: Email/phone + password login.
			username := strings.TrimSpace(email)
			if username == "" {
				if !isInputTTY(app.Stdin) {
					return output.NewError(output.ExitUsage, "missing_email", "specify --email in non-interactive mode", nil)
				}
				fmt.Fprint(app.Stderr, i18n.T("login.prompt_user"))
				line, err := readLine(app.Stdin)
				if err != nil {
					return output.NewError(output.ExitUsage, "read_error", err.Error(), err)
				}
				username = strings.TrimSpace(line)
				if username == "" {
					return output.NewError(output.ExitUsage, "missing_email", "email or phone cannot be empty", nil)
				}
			}

			var password string
			if passwordStdin {
				line, err := readLine(app.Stdin)
				if err != nil {
					return output.NewError(output.ExitUsage, "read_error", err.Error(), err)
				}
				password = strings.TrimRight(line, "\r\n")
			} else {
				pw, err := readSecret(app, "Password: ", true)
				if err != nil {
					return err
				}
				password = pw
			}
			if password == "" {
				return output.NewError(output.ExitUsage, "empty_password", "password cannot be empty", nil)
			}

			var (
				loginResp     *api.LoginResponse
				matchedRegion string
				matchedBase   string
				lastErr       error
			)
			for _, reg := range regions {
				base := app.BaseURL
				if base == "" {
					base, _ = config.BaseURLForRegion(reg)
				}
				c := api.NewClient(base, "")
				c.Verbose = app.Verbose
				c.LogWriter = app.Stderr
				resp, lErr := c.Login(ctx, username, password)
				if lErr == nil {
					loginResp = resp
					matchedRegion = reg
					matchedBase = base
					break
				}
				lastErr = lErr
			}
			if loginResp == nil {
				return output.NewError(output.ExitAuth, "login_failed", fmt.Sprintf("login failed: %v", lastErr), lastErr)
			}

			creds := &auth.Credentials{
				AccessToken:  loginResp.EffectiveToken(),
				RefreshToken: loginResp.RefreshToken,
				Region:       matchedRegion,
			}
			if remember {
				creds.Username = username
				creds.Password = password
			}

			user := loginResp.User
			if user == nil {
				c := api.NewClient(matchedBase, creds.AccessToken)
				c.Verbose = app.Verbose
				c.LogWriter = app.Stderr
				if u, uErr := c.GetMe(ctx); uErr == nil {
					user = u
				}
			}
			return finishLogin(ctx, app, creds, user, matchedRegion, matchedBase)
		},
	}

	cmd.Flags().StringVarP(&email, "email", "u", "", "XT-Cloud account email or phone number")
	cmd.Flags().StringVar(&regionFlag, "region", "auto", "Account region: auto, cc (overseas), or cn (China)")
	cmd.Flags().StringVar(&tokenMode, "token", "", "Pass '-' to import xt_token securely from prompt/stdin (for Google/Apple OAuth users)")
	cmd.Flags().BoolVar(&passwordStdin, "password-stdin", false, "Read password from stdin")
	cmd.Flags().BoolVar(&remember, "remember", false, "Store password with the session credentials to allow automatic silent re-login when JWT expires")
	return cmd
}

func finishLogin(ctx context.Context, app *App, creds *auth.Credentials, user *api.User, region, baseURL string) error {
	backend, err := app.AuthStore.Save(creds)
	if err != nil {
		if errors.Is(err, auth.ErrSecureStorageUnavailable) {
			return output.NewError(output.ExitAuth, "secure_storage_unavailable", err.Error(), err)
		}
		return output.NewError(output.ExitError, "auth_save_failed", err.Error(), err)
	}

	cfg, err := config.Load()
	if err != nil {
		cfg = &config.Config{}
	}
	cfg.Region = region
	if app.BaseURL != "" {
		cfg.BaseURL = baseURL
	} else {
		cfg.BaseURL = ""
	}
	if user != nil {
		cfg.Email = user.Email
		cfg.Nickname = user.Nickname
		cfg.UserNumber = user.UserNumber
	}

	// Fetch bound devices to auto-select if the user has exactly one reader.
	c := api.NewClient(baseURL, creds.AccessToken)
	c.Verbose = app.Verbose
	c.LogWriter = app.Stderr
	devices, _ := c.ListDevices(ctx)
	if len(devices) == 1 && cfg.DefaultDevice == "" {
		cfg.DefaultDevice = devices[0].CanonicalID()
	}
	if err := cfg.Save(); err != nil {
		return output.NewError(output.ExitError, "config_save_failed", err.Error(), err)
	}

	var expiresAt string
	if claims, err := auth.DecodeJWTClaims(creds.AccessToken); err == nil && !claims.ExpiresTime().IsZero() {
		expiresAt = claims.ExpiresTime().Format(time.RFC3339)
	}

	res := map[string]any{
		"authenticated":  true,
		"region":         region,
		"base_url":       baseURL,
		"storage":        backend,
		"token_expires":  expiresAt,
		"devices_count":  len(devices),
		"default_device": cfg.DefaultDevice,
		"user":           user,
	}
	if app.JSON {
		return output.WriteJSON(app.Stdout, res)
	}
	who := "account"
	if user != nil {
		who = user.Nickname
		if user.Email != "" {
			who += fmt.Sprintf(" (%s)", user.Email)
		}
	}
	fmt.Fprintln(app.Stdout, i18n.T("login.signed_in", region, who))
	fmt.Fprintln(app.Stdout, i18n.T("login.saved", backend))
	if expiresAt != "" {
		fmt.Fprintln(app.Stdout, i18n.T("login.expires", expiresAt))
	}
	if len(devices) == 1 {
		fmt.Fprintln(app.Stdout, i18n.T("login.default_device", devices[0].DisplayName(), devices[0].CanonicalID()))
	} else if len(devices) > 1 {
		fmt.Fprintln(app.Stdout, i18n.T("login.many_devices", len(devices)))
	}
	return nil
}

func newLogoutCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Sign out and remove saved local credentials",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), 15*time.Second)
			defer cancel()

			_, creds, client, _, _ := app.loadConfigAndClient(false)
			serverLoggedOut := false
			if client != nil && creds != nil && creds.AccessToken != "" && creds.Backend != "env" {
				if err := client.Logout(ctx); err == nil {
					serverLoggedOut = true
				}
			}
			if err := app.AuthStore.Clear(); err != nil {
				return output.NewError(output.ExitError, "logout_failed", err.Error(), err)
			}
			if app.JSON {
				return output.WriteJSON(app.Stdout, map[string]any{
					"logged_out":        true,
					"server_logged_out": serverLoggedOut,
				})
			}
			fmt.Fprintln(app.Stdout, i18n.T("logout.done"))
			return nil
		},
	}
}

func newWhoAmICmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show the currently authenticated XT-Cloud user and session expiry",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), 20*time.Second)
			defer cancel()

			cfg, creds, client, region, err := app.loadConfigAndClient(true)
			if err != nil {
				return err
			}
			var user *api.User
			if err := app.withAutoRelogin(ctx, client, creds, func() error {
				var uErr error
				user, uErr = client.GetMe(ctx)
				return uErr
			}); err != nil {
				return mapError(err)
			}

			var expiresAt string
			var expired bool
			if claims, cErr := auth.DecodeJWTClaims(creds.AccessToken); cErr == nil && !claims.ExpiresTime().IsZero() {
				expiresAt = claims.ExpiresTime().Format(time.RFC3339)
				expired = claims.IsExpired(0)
			}

			res := map[string]any{
				"user":           user,
				"region":         region,
				"base_url":       client.BaseURL,
				"storage":        creds.Backend,
				"token_expires":  expiresAt,
				"token_expired":  expired,
				"default_device": cfg.DefaultDevice,
			}
			if app.JSON {
				return output.WriteJSON(app.Stdout, res)
			}
			fmt.Fprintf(app.Stdout, "Nickname:       %s\n", user.Nickname)
			if user.Email != "" {
				fmt.Fprintf(app.Stdout, "Email:          %s\n", user.Email)
			}
			fmt.Fprintf(app.Stdout, "User Number:    %d\n", user.UserNumber)
			fmt.Fprintf(app.Stdout, "Region:         %s (%s)\n", region, client.BaseURL)
			fmt.Fprintf(app.Stdout, "Auth Storage:   %s\n", creds.Backend)
			if expiresAt != "" {
				fmt.Fprintf(app.Stdout, "Token Expires:  %s\n", expiresAt)
			}
			if cfg.DefaultDevice != "" {
				fmt.Fprintf(app.Stdout, "Default Device: %s\n", cfg.DefaultDevice)
			}
			return nil
		},
	}
}

func newDoctorCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Diagnose XT-Cloud connectivity, authentication, devices, and task queue",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
			defer cancel()

			type check struct {
				Name   string `json:"name"`
				Status string `json:"status"` // "ok", "warn", "fail"
				Detail string `json:"detail"`
			}
			var checks []check
			hasFail := false

			cfg, creds, client, region, err := app.loadConfigAndClient(false)
			if err != nil {
				return err
			}

			// 1. Reachability check.
			if err := client.CheckDeviceModels(ctx); err != nil {
				hasFail = true
				checks = append(checks, check{Name: "api_reachability", Status: "fail", Detail: fmt.Sprintf("%s unreachable: %v", client.BaseURL, err)})
			} else {
				checks = append(checks, check{Name: "api_reachability", Status: "ok", Detail: fmt.Sprintf("%s (region=%s) reachable", client.BaseURL, region)})
			}

			// 2. Local token check.
			if creds == nil || creds.AccessToken == "" {
				hasFail = true
				checks = append(checks, check{Name: "credentials", Status: "fail", Detail: "not logged in; run `xteink login`"})
			} else {
				detail := fmt.Sprintf("loaded from %s", creds.Backend)
				status := "ok"
				if claims, cErr := auth.DecodeJWTClaims(creds.AccessToken); cErr == nil && !claims.ExpiresTime().IsZero() {
					rem := time.Until(claims.ExpiresTime()).Round(time.Minute)
					if rem <= 0 {
						status = "fail"
						hasFail = true
						detail += fmt.Sprintf(" (JWT expired at %s)", claims.ExpiresTime().Format(time.RFC3339))
					} else if rem < 24*time.Hour {
						status = "warn"
						detail += fmt.Sprintf(" (expires soon: %s)", rem)
					} else {
						detail += fmt.Sprintf(" (expires in %d days)", int(rem.Hours()/24))
					}
				}
				checks = append(checks, check{Name: "credentials", Status: status, Detail: detail})
			}

			// 3. Authenticated user check.
			if creds != nil && creds.AccessToken != "" {
				u, uErr := client.GetMe(ctx)
				if uErr != nil {
					hasFail = true
					checks = append(checks, check{Name: "user_profile", Status: "fail", Detail: uErr.Error()})
				} else {
					checks = append(checks, check{Name: "user_profile", Status: "ok", Detail: fmt.Sprintf("%s (#%d)", u.Nickname, u.UserNumber)})
				}

				// 4. Devices check.
				devs, dErr := client.ListDevices(ctx)
				if dErr != nil {
					hasFail = true
					checks = append(checks, check{Name: "devices", Status: "fail", Detail: dErr.Error()})
				} else if len(devs) == 0 {
					checks = append(checks, check{Name: "devices", Status: "warn", Detail: "no devices bound"})
				} else {
					checks = append(checks, check{Name: "devices", Status: "ok", Detail: fmt.Sprintf("%d bound (%s)", len(devs), devs[0].DisplayName())})

					// 5. Tasks queue check on default/first device.
					target := &devs[0]
					if cfg.DefaultDevice != "" {
						for i := range devs {
							if devs[i].CanonicalID() == cfg.DefaultDevice || devs[i].ID == cfg.DefaultDevice {
								target = &devs[i]
								break
							}
						}
					}
					tl, tErr := client.ListTasks(ctx, api.TaskListOptions{Device: target, Page: 1, PageSize: 5})
					if tErr != nil {
						hasFail = true
						checks = append(checks, check{Name: "task_queue", Status: "fail", Detail: tErr.Error()})
					} else {
						checks = append(checks, check{
							Name:   "task_queue",
							Status: "ok",
							Detail: fmt.Sprintf("total=%d pending=%d processing=%d done=%d", tl.Total, tl.TotalPending, tl.TotalProcessing, tl.TotalDone),
						})
					}
				}
			}

			summary := map[string]any{
				"healthy": !hasFail,
				"region":  region,
				"base":    client.BaseURL,
				"checks":  checks,
			}
			if app.JSON {
				if hasFail {
					return &output.CLIError{
						Code:     "doctor_failed",
						Message:  "one or more doctor checks failed",
						Data:     summary,
						ExitCode: output.ExitError,
					}
				}
				return output.WriteJSON(app.Stdout, summary)
			}

			for _, ch := range checks {
				mark := "[OK]  "
				if ch.Status == "warn" {
					mark = "[WARN]"
				} else if ch.Status == "fail" {
					mark = "[FAIL]"
				}
				fmt.Fprintf(app.Stdout, "%s %-18s %s\n", mark, ch.Name, ch.Detail)
			}
			if hasFail {
				return output.NewError(output.ExitError, "doctor_failed", "one or more doctor checks failed", nil)
			}
			return nil
		},
	}
}

func isInputTTY(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	return output.IsTTY(f)
}

func readLine(r io.Reader) (string, error) {
	br := bufio.NewReader(r)
	line, err := br.ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// portalHint names the web portal(s) to copy a token from for the regions tried.
func portalHint(regions []string) string {
	if len(regions) == 1 {
		if u := config.PortalURL(regions[0]); u != "" {
			return u
		}
	}
	return i18n.T("login.portal_any", config.PortalURLOverseas, config.PortalURLChina)
}

// normalizePastedToken cleans up a token copied from the browser: DevTools prints
// localStorage values wrapped in quotes ('eyJ...' or "eyJ..."), and some users
// copy the whole Authorization header value ("Bearer eyJ...").
func normalizePastedToken(raw string) string {
	tok := strings.TrimSpace(raw)
	for {
		prev := tok
		if len(tok) >= 2 {
			first, last := tok[0], tok[len(tok)-1]
			if first == last && (first == '\'' || first == '"' || first == '`') {
				tok = strings.TrimSpace(tok[1 : len(tok)-1])
			}
		}
		if len(tok) >= 7 && strings.EqualFold(tok[:7], "bearer ") {
			tok = strings.TrimSpace(tok[7:])
		}
		if tok == prev {
			return tok
		}
	}
}

func readSecret(app *App, prompt string, requireTTY bool) (string, error) {
	if f, ok := app.Stdin.(*os.File); ok && output.IsTTY(f) {
		fmt.Fprint(app.Stderr, prompt)
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(app.Stderr)
		if err != nil {
			return "", output.NewError(output.ExitUsage, "read_secret_failed", err.Error(), err)
		}
		return strings.TrimSpace(string(b)), nil
	}
	if requireTTY {
		return "", output.NewError(output.ExitUsage, "tty_required", "stdin is not a TTY; use --password-stdin or --token -", nil)
	}
	raw, err := io.ReadAll(io.LimitReader(app.Stdin, 64*1024))
	if err != nil {
		return "", output.NewError(output.ExitUsage, "read_secret_failed", err.Error(), err)
	}
	return strings.TrimSpace(string(raw)), nil
}
