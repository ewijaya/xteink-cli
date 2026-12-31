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

	"github.com/ewijaya/xteink-cli/internal/api"
	"github.com/ewijaya/xteink-cli/internal/auth"
	"github.com/ewijaya/xteink-cli/internal/output"
	"github.com/ewijaya/xteink-cli/internal/relay"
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

type failingKeyring struct{}

func (failingKeyring) Get(string, string) (string, error)    { return "", errors.New("keyring unavailable") }
func (failingKeyring) Set(string, string, string) error      { return errors.New("keyring unavailable") }
func (failingKeyring) Delete(string, string) error           { return errors.New("keyring unavailable") }

func TestCLILoginFailsClosedWhenSecureStorageUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/user/me" {
			_ = json.NewEncoder(w).Encode(api.User{ID: "u1", Nickname: "mockuser"})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	cfgDir := t.TempDir()
	t.Setenv("XTEINK_CONFIG_DIR", cfgDir)
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	t.Setenv("XTEINK_SECRET_DIR", "")
	t.Setenv("XTEINK_TOKEN", "")
	t.Setenv("XT_TOKEN", "")

	var stdout, stderr bytes.Buffer
	app := &App{
		Stdin:     strings.NewReader("mock_jwt_token\n"),
		Stdout:    &stdout,
		Stderr:    &stderr,
		AuthStore: &auth.Store{Keyring: failingKeyring{}},
	}
	cmd := NewRootCmd(app)
	cmd.SetArgs([]string{"--json", "--base-url", srv.URL, "login", "--token", "-"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	err := cmd.Execute()
	code := output.WriteError(&stdout, &stderr, app.JSON, mapError(err))
	if code != output.ExitAuth {
		t.Fatalf("expected ExitAuth (%d), got %d (out=%s)", output.ExitAuth, code, stdout.String())
	}
	var env output.Envelope
	if uErr := json.Unmarshal(stdout.Bytes(), &env); uErr != nil {
		t.Fatalf("invalid json: %v (%s)", uErr, stdout.String())
	}
	if env.OK || env.Error == nil || env.Error.Code != "secure_storage_unavailable" {
		t.Fatalf("expected secure_storage_unavailable error, got %+v", env)
	}
	if _, statErr := os.Stat(filepath.Join(cfgDir, "credentials.json")); !os.IsNotExist(statErr) {
		t.Fatalf("plaintext credentials.json must not be created when secure storage is missing")
	}
}

type mockRelayUpstream struct{}

func (mockRelayUpstream) PushBytes(ctx context.Context, opts api.PushBytesOptions) (*api.PushResult, error) {
	return &api.PushResult{Kind: "file", DeviceID: opts.Device.CanonicalID(), Filename: opts.Filename, SavePath: "/Pushed Books/" + opts.Filename, Status: "pending", TaskID: "t_cli_1"}, nil
}
func (mockRelayUpstream) PushURL(ctx context.Context, device *api.Device, targetURL, savePath string, clean, summary bool) (*api.PushResult, error) {
	return &api.PushResult{Kind: "url", DeviceID: device.CanonicalID(), SavePath: "/Pushed Books/Web_2027-01-01", Status: "pending", TaskID: "t_cli_url"}, nil
}
func (mockRelayUpstream) ListTasks(ctx context.Context, opts api.TaskListOptions) (*api.TaskListResponse, error) {
	return &api.TaskListResponse{Success: true, Total: 1, Tasks: []api.Task{{TaskID: "t_cli_url", Status: "done", SavePath: "/Pushed Books/Web_2027-01-01"}}}, nil
}

func TestCLISendAndTasksThroughScopedRelay(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	tokStore := relay.NewTokenStore(filepath.Join(t.TempDir(), "relay-tokens.json"))
	dev := &api.Device{DeviceID: "DEV_PINNED", DeviceType: "ESP32S3_X4_TL", ModelName: "XTEINK X4Pro"}
	rawTok, rec, err := tokStore.Create("assistant", dev.DeviceID, nil, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	rSrv, err := relay.NewServer(relay.Config{
		PinnedDevice: dev,
		Tokens:       tokStore,
		Upstream:     mockRelayUpstream{},
		Now:          func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(rSrv)
	defer ts.Close()

	// Note: NO XT-Cloud token set; only scoped relay token!
	t.Setenv("XTEINK_CONFIG_DIR", t.TempDir())
	t.Setenv("XTEINK_TOKEN", "")
	t.Setenv("XT_TOKEN", "")
	t.Setenv("XTEINK_RELAY_TOKEN", rawTok)

	var stdout, stderr bytes.Buffer
	app := &App{
		Stdin:     strings.NewReader(""),
		Stdout:    &stdout,
		Stderr:    &stderr,
		AuthStore: &auth.Store{DisableKeyring: true},
	}
	cmd := NewRootCmd(app)
	cmd.SetArgs([]string{"--json", "--relay", ts.URL, "send", "--url", "https://example.com/essay"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.Execute(); err != nil {
		t.Fatalf("send --url --relay failed: %v", err)
	}
	if !strings.Contains(stdout.String(), `"task_id": "t_cli_url"`) {
		t.Fatalf("unexpected relay send output: %s", stdout.String())
	}

	// Revoke token and verify CLI returns ExitAuth.
	if _, err := tokStore.Revoke(rec.ID, now); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	cmd2 := NewRootCmd(app)
	cmd2.SetArgs([]string{"--json", "--relay", ts.URL, "tasks"})
	cmd2.SilenceErrors = true
	cmd2.SilenceUsage = true
	err2 := cmd2.Execute()
	code := output.WriteError(&stdout, &stderr, app.JSON, mapError(err2))
	if code != output.ExitAuth || !strings.Contains(stdout.String(), "relay_token_revoked") {
		t.Fatalf("expected ExitAuth + relay_token_revoked, got code=%d out=%s", code, stdout.String())
	}
}
