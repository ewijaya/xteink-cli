package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ewijaya/xteink-cli/internal/auth"
	"github.com/ewijaya/xteink-cli/internal/output"
)

func TestCLIJSONEnvelopeAndExitCodes(t *testing.T) {
	t.Setenv("XTEINK_CONFIG_DIR", t.TempDir())
	t.Setenv("XTEINK_NO_KEYRING", "1")
	t.Setenv("XTEINK_TOKEN", "")
	t.Setenv("XT_TOKEN", "")

	var stdout, stderr bytes.Buffer
	app := &App{
		Stdin:     strings.NewReader(""),
		Stdout:    &stdout,
		Stderr:    &stderr,
		AuthStore: &auth.Store{DisableKeyring: true},
	}
	cmd := NewRootCmd(app)
	cmd.SetArgs([]string{"--json", "whoami"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	err := cmd.Execute()
	code := output.WriteError(&stdout, &stderr, app.JSON, mapError(err))
	if code != output.ExitAuth {
		t.Fatalf("expected ExitAuth (%d), got %d (out=%s)", output.ExitAuth, code, stdout.String())
	}
	var env output.Envelope
	if uErr := json.Unmarshal(stdout.Bytes(), &env); uErr != nil {
		t.Fatalf("invalid json envelope: %v (%s)", uErr, stdout.String())
	}
	if env.OK || env.Error == nil || env.Error.Code != "not_authenticated" {
		t.Fatalf("unexpected envelope: %+v", env)
	}
}

func TestCLISendDryRunWithEnvToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/device/binding":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data": []map[string]any{{
					"id":          "uuid-x4",
					"device_id":   "13800308_X4PRO",
					"device_type": "ESP32S3_X4_TL",
					"model_name":  "XTEINK X4Pro",
				}},
			})
		default:
			t.Fatalf("dry-run should not call %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	t.Setenv("XTEINK_CONFIG_DIR", t.TempDir())
	t.Setenv("XTEINK_NO_KEYRING", "1")
	t.Setenv("XTEINK_TOKEN", "test_jwt_token")

	var stdout, stderr bytes.Buffer
	app := &App{
		Stdin:     strings.NewReader(""),
		Stdout:    &stdout,
		Stderr:    &stderr,
		AuthStore: &auth.Store{DisableKeyring: true},
	}
	cmd := NewRootCmd(app)
	cmd.SetArgs([]string{"--json", "--base-url", srv.URL, "send", "--text", "Hello X4Pro", "--title", "Greeting", "--dry-run"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.Execute(); err != nil {
		t.Fatalf("send --dry-run failed: %v", err)
	}

	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			Kind     string `json:"kind"`
			DeviceID string `json:"device_id"`
			SavePath string `json:"save_path"`
			DryRun   bool   `json:"dry_run"`
			Status   string `json:"status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("decode json: %v (%s)", err, stdout.String())
	}
	if !env.OK || !env.Data.DryRun || env.Data.DeviceID != "13800308_X4PRO" || env.Data.SavePath != "/Pushed Books/Greeting.txt" {
		t.Fatalf("unexpected dry-run output: %+v", env)
	}
}

func TestCLIDoctorJSONEmitsSingleDocumentOnFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/device/device-models" {
			_, _ = w.Write([]byte(`{"success":true,"data":[]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	t.Setenv("XTEINK_CONFIG_DIR", t.TempDir())
	t.Setenv("XTEINK_NO_KEYRING", "1")
	t.Setenv("XTEINK_TOKEN", "")
	t.Setenv("XT_TOKEN", "")

	var stdout, stderr bytes.Buffer
	app := &App{
		Stdin:     strings.NewReader(""),
		Stdout:    &stdout,
		Stderr:    &stderr,
		AuthStore: &auth.Store{DisableKeyring: true},
	}
	cmd := NewRootCmd(app)
	cmd.SetArgs([]string{"--json", "--base-url", srv.URL, "doctor"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	err := cmd.Execute()
	code := output.WriteError(&stdout, &stderr, app.JSON, mapError(err))
	if code != output.ExitError {
		t.Fatalf("expected ExitError, got %d", code)
	}
	var env output.Envelope
	if uErr := json.Unmarshal(stdout.Bytes(), &env); uErr != nil {
		t.Fatalf("expected single valid JSON envelope, got error %v:\n%s", uErr, stdout.String())
	}
	if env.OK || env.Error == nil || env.Error.Code != "doctor_failed" || env.Data == nil {
		t.Fatalf("unexpected doctor failure envelope: %+v", env)
	}
}
