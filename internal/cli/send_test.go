package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ewijaya/xteink-cli/internal/auth"
	"github.com/ewijaya/xteink-cli/internal/i18n"
	"github.com/ewijaya/xteink-cli/internal/output"
)

// Human-readable output is localized; pin tests to English so they pass on
// machines with a Chinese locale.
func TestMain(m *testing.M) {
	i18n.Set(i18n.EN)
	os.Exit(m.Run())
}

func TestNormalizePastedToken(t *testing.T) {
	cases := map[string]string{
		"eyJabc":          "eyJabc",
		"  eyJabc \n":     "eyJabc",
		"'eyJabc'":        "eyJabc",
		`"eyJabc"`:        "eyJabc",
		"`eyJabc`":        "eyJabc",
		"Bearer eyJabc":   "eyJabc",
		"bearer eyJabc":   "eyJabc",
		`"Bearer eyJabc"`: "eyJabc",
		`'"eyJabc"'`:      "eyJabc",
		"'eyJabc":         "'eyJabc",
		"":                "",
		"''":              "",
	}
	for in, want := range cases {
		if got := normalizePastedToken(in); got != want {
			t.Errorf("normalizePastedToken(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCLISendContinuesAfterFailedFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/device/binding" {
			t.Fatalf("dry-run should not call %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"data": []map[string]any{{
				"id":          "uuid-x4",
				"device_id":   "13800308_X4PRO",
				"device_type": "ESP32S3_X4_TL",
				"model_name":  "XTEINK X4Pro",
			}},
		})
	}))
	defer srv.Close()

	t.Setenv("XTEINK_CONFIG_DIR", t.TempDir())
	t.Setenv("XTEINK_NO_KEYRING", "1")
	t.Setenv("XTEINK_TOKEN", "test_jwt_token")

	dir := t.TempDir()
	first := filepath.Join(dir, "first.epub")
	last := filepath.Join(dir, "last.epub")
	for _, p := range []string{first, last} {
		if err := os.WriteFile(p, []byte("epub"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	missing := filepath.Join(dir, "missing.epub")

	var stdout, stderr bytes.Buffer
	app := &App{
		Stdin:     strings.NewReader(""),
		Stdout:    &stdout,
		Stderr:    &stderr,
		AuthStore: &auth.Store{DisableKeyring: true},
	}
	cmd := NewRootCmd(app)
	cmd.SetArgs([]string{"--json", "--base-url", srv.URL, "send", first, missing, last, "--dry-run"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected partial failure error")
	}
	code := output.WriteError(&stdout, &stderr, app.JSON, mapError(err))
	if code != output.ExitError {
		t.Fatalf("exit code = %d, want %d", code, output.ExitError)
	}

	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			Count   int `json:"count"`
			Failed  int `json:"failed"`
			Results []struct {
				Filename string `json:"filename"`
			} `json:"results"`
			Failures []sendFailure `json:"failures"`
		} `json:"data"`
		Error *output.ErrorBody `json:"error"`
	}
	if uErr := json.Unmarshal(stdout.Bytes(), &env); uErr != nil {
		t.Fatalf("want a single JSON document: %v (%s)", uErr, stdout.String())
	}
	if env.OK || env.Error == nil || env.Error.Code != "partial_failure" {
		t.Fatalf("unexpected envelope: %+v", env)
	}
	if env.Data.Count != 2 || env.Data.Failed != 1 || env.Data.Failures[0].Path != missing {
		t.Fatalf("want 2 queued and %s failed, got %+v", missing, env.Data)
	}
}

func TestSendEachSkipsRestAfterAuthError(t *testing.T) {
	var calls []string
	failures, err := sendEach(context.Background(), []string{"a", "b", "c"}, time.Minute, func(_ context.Context, p string) error {
		calls = append(calls, p)
		return output.NewError(output.ExitAuth, "auth_expired", "session expired", nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("want 1 attempt after auth error, got %v", calls)
	}
	if len(failures) != 3 || failures[1].Code != "skipped" || failures[2].exitCode != output.ExitAuth {
		t.Fatalf("unexpected failures: %+v", failures)
	}
}

func TestSendOneReportsTimeout(t *testing.T) {
	err := sendOne(context.Background(), 10*time.Millisecond, func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})
	var cliErr *output.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != "timeout" || !strings.Contains(cliErr.Message, "--timeout") {
		t.Fatalf("want timeout CLIError, got %v", err)
	}
}

func TestCLIVersionFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	app := &App{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr}
	cmd := NewRootCmd(app)
	cmd.SetOut(&stdout)
	cmd.SetArgs([]string{"--version"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("--version failed: %v", err)
	}
	if !strings.HasPrefix(stdout.String(), "xteink ") {
		t.Fatalf("unexpected --version output: %q", stdout.String())
	}
}
