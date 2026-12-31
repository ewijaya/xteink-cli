package relay

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ewijaya/xteink-cli/internal/api"
)

type mockUpstream struct {
	pushBytesErr error
	pushURLErr   error
	listTasksErr error
	pushedFiles  []string
	pushedURLs   []string
	tasks        []api.Task
}

func (m *mockUpstream) PushBytes(ctx context.Context, opts api.PushBytesOptions) (*api.PushResult, error) {
	if m.pushBytesErr != nil {
		return nil, m.pushBytesErr
	}
	m.pushedFiles = append(m.pushedFiles, opts.Filename)
	return &api.PushResult{
		Kind:        "file",
		DeviceID:    opts.Device.CanonicalID(),
		DeviceName:  opts.Device.DisplayName(),
		Filename:    opts.Filename,
		SavePath:    "/Pushed Books/" + opts.Filename,
		Status:      "pending",
		TaskID:      "task_file_1",
		DownloadURL: "https://internal-oss-signed-url.example.com/secret",
	}, nil
}

func (m *mockUpstream) PushURL(ctx context.Context, device *api.Device, targetURL, savePath string, clean, summary bool) (*api.PushResult, error) {
	if m.pushURLErr != nil {
		return nil, m.pushURLErr
	}
	m.pushedURLs = append(m.pushedURLs, targetURL)
	return &api.PushResult{
		Kind:       "url",
		DeviceID:   device.CanonicalID(),
		DeviceName: device.DisplayName(),
		SavePath:   "/Pushed Books/Web_2027-01-01",
		Status:     "pending",
		TaskID:     "task_url_1",
	}, nil
}

func (m *mockUpstream) ListTasks(ctx context.Context, opts api.TaskListOptions) (*api.TaskListResponse, error) {
	if m.listTasksErr != nil {
		return nil, m.listTasksErr
	}
	return &api.TaskListResponse{
		Success:      true,
		Total:        len(m.tasks),
		TotalPending: len(m.tasks),
		Tasks:        m.tasks,
	}, nil
}

func newTestRelay(t *testing.T, up *mockUpstream, nowFn func() time.Time) (*httptest.Server, *TokenStore, string, *bytes.Buffer) {
	t.Helper()
	store := NewTokenStore(filepath.Join(t.TempDir(), "relay-tokens.json"))
	dev := &api.Device{
		ID:         "uuid-x4",
		DeviceID:   "13800308_MOCK_X4PRO",
		DeviceType: "ESP32S3_X4_TL",
		ModelName:  "XTEINK X4Pro",
	}
	var logs bytes.Buffer
	srv, err := NewServer(Config{
		PinnedDevice:      dev,
		Tokens:            store,
		Upstream:          up,
		AllowedExtensions: []string{"epub", "txt", "xtcz"},
		MaxUploadBytes:    1 << 20,
		RequestsPerMinute: 100,
		Now:               nowFn,
		LogWriter:         &logs,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return ts, store, dev.DeviceID, &logs
}

func TestRelaySuccessSendFileURLTasksAndCFHeaders(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	up := &mockUpstream{
		tasks: []api.Task{
			{
				TaskID:        "task_file_1",
				Status:        "pending",
				TaskType:      "download",
				SavePath:      "/Pushed Books/essay.epub",
				DeviceID:      "13800308_MOCK_X4PRO",
				FileURL:       "https://internal-secret-oss-url.example.com/do-not-expose",
				InputFileURL:  "https://internal-secret-oss-url.example.com/in",
				OutputFileURL: "https://internal-secret-oss-url.example.com/out",
			},
		},
	}

	var gotCFID, gotCFSec string
	ts, store, devID, _ := newTestRelay(t, up, func() time.Time { return now })
	// Wrap server to verify CF-Access headers arrive on client calls.
	wrapper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCFID = r.Header.Get("CF-Access-Client-Id")
		gotCFSec = r.Header.Get("CF-Access-Client-Secret")
		ts.Config.Handler.ServeHTTP(w, r)
	}))
	defer wrapper.Close()

	rawTok, _, err := store.Create("duet", devID, nil, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}

	// Ensure raw token is NOT stored on disk.
	storedBytes, _ := os.ReadFile(store.path)
	if strings.Contains(string(storedBytes), rawTok) {
		t.Fatalf("raw relay token must never be persisted on disk")
	}

	var clientLogs bytes.Buffer
	client := NewClient(wrapper.URL, rawTok)
	client.CFAccessClientID = "cf-id-123"
	client.CFAccessClientSec = "cf-secret-super-sensitive"
	client.Verbose = true
	client.LogWriter = &clientLogs

	epubPath := filepath.Join(t.TempDir(), "essay.epub")
	if err := os.WriteFile(epubPath, []byte("PK\x03\x04mock-epub"), 0o600); err != nil {
		t.Fatal(err)
	}

	pushRes, err := client.SendFile(context.Background(), epubPath, "")
	if err != nil {
		t.Fatalf("SendFile via relay failed: %v", err)
	}
	if pushRes.TaskID != "task_file_1" || pushRes.DeviceID != devID {
		t.Fatalf("unexpected pushRes: %+v", pushRes)
	}
	if gotCFID != "cf-id-123" || gotCFSec != "cf-secret-super-sensitive" {
		t.Fatalf("CF-Access headers not forwarded")
	}

	urlRes, err := client.SendURL(context.Background(), "https://example.com/article", "", true, false)
	if err != nil {
		t.Fatalf("SendURL via relay failed: %v", err)
	}
	if urlRes.TaskID != "task_url_1" {
		t.Fatalf("unexpected urlRes: %+v", urlRes)
	}

	tasksRes, err := client.ListTasks(context.Background(), "", "")
	if err != nil {
		t.Fatalf("ListTasks via relay failed: %v", err)
	}
	if len(tasksRes.Tasks) != 1 || tasksRes.Tasks[0].TaskID != "task_file_1" {
		t.Fatalf("unexpected tasks: %+v", tasksRes)
	}

	singleTask, err := client.GetTask(context.Background(), "task_file_1")
	if err != nil || singleTask.Status != "pending" {
		t.Fatalf("GetTask failed: %+v err=%v", singleTask, err)
	}

	// Ensure verbose logs never leak tokens or CF secret.
	logText := clientLogs.String()
	if strings.Contains(logText, rawTok) || strings.Contains(logText, "cf-secret-super-sensitive") {
		t.Fatalf("secrets leaked into relay client logs: %s", logText)
	}
}

func TestRelayDenialRevokedInvalidScopeExtensionSSRFAndRoutes(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	up := &mockUpstream{}
	ts, store, devID, _ := newTestRelay(t, up, func() time.Time { return now })

	rawTok, rec, err := store.Create("dots", devID, nil, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	roTok, _, err := store.Create("observer", devID, []string{ScopeTasksRead}, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Missing token -> 401 relay_token_missing.
	resp, err := http.Get(ts.URL + "/v1/tasks")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for missing token, got %d", resp.StatusCode)
	}

	// 2. Invalid token -> 401 relay_token_invalid.
	badClient := NewClient(ts.URL, "xtr_wrong_token")
	if _, err := badClient.ListTasks(context.Background(), "", ""); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("expected invalid relay token error, got %v", err)
	}

	// 3. Read-only token calling SendURL -> 403 insufficient_scope.
	roClient := NewClient(ts.URL, roTok)
	if _, err := roClient.SendURL(context.Background(), "https://example.com/a", "", true, false); err == nil {
		t.Fatalf("expected read-only relay token to be denied SendURL")
	}

	// 4. Disallowed file extension (.exe) -> 403 disallowed_extension.
	goodClient := NewClient(ts.URL, rawTok)
	exePath := filepath.Join(t.TempDir(), "payload.exe")
	_ = os.WriteFile(exePath, []byte("MZ"), 0o600)
	if _, err := goodClient.SendFile(context.Background(), exePath, ""); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("expected disallowed extension rejection, got %v", err)
	}

	// 5. SSRF private/loopback URL -> 400 invalid_url.
	if _, err := goodClient.SendURL(context.Background(), "http://127.0.0.1:8080/internal", "", true, false); err == nil {
		t.Fatalf("expected loopback SSRF URL rejection")
	}
	if _, err := goodClient.SendURL(context.Background(), "http://169.254.169.254/latest/meta-data/", "", true, false); err == nil {
		t.Fatalf("expected link-local metadata SSRF rejection")
	}

	// 6. Disallowed routes (/api/v1/user/me, /v1/login) -> 404.
	for _, p := range []string{"/api/v1/user/me", "/v1/login", "/v1/devices"} {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+p, nil)
		req.Header.Set("Authorization", "Bearer "+rawTok)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 on forbidden route %s, got %d", p, r.StatusCode)
		}
	}

	// 7. Device mismatch override attempt -> 403 device_mismatch.
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/send/url", strings.NewReader(`{"url":"https://example.com","device_id":"OTHER_DEVICE"}`))
	req.Header.Set("Authorization", "Bearer "+rawTok)
	req.Header.Set("Content-Type", "application/json")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 device_mismatch, got %d", r.StatusCode)
	}

	// 8. Revoke token -> immediate 401 relay_token_revoked.
	if _, err := store.Revoke(rec.ID, now); err != nil {
		t.Fatal(err)
	}
	_, err = goodClient.ListTasks(context.Background(), "", "")
	var apiErr *api.APIError
	if err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("expected revoked error, got %v", err)
	}
	if ok := func() bool { return err != nil && strings.Contains(err.Error(), "revoked") }(); !ok {
		t.Fatalf("unexpected revoked error: %v (%T)", err, apiErr)
	}
}

func TestRelayExpiryTokenAndUpstreamAuthExpired(t *testing.T) {
	currentTime := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	up := &mockUpstream{}
	ts, store, devID, _ := newTestRelay(t, up, func() time.Time { return currentTime })

	rawTok, _, err := store.Create("ephemeral", devID, nil, 1*time.Hour, currentTime)
	if err != nil {
		t.Fatal(err)
	}
	client := NewClient(ts.URL, rawTok)

	// Works before expiry.
	if _, err := client.ListTasks(context.Background(), "", ""); err != nil {
		t.Fatalf("expected success before expiry: %v", err)
	}

	// Simulate upstream XT-Cloud JWT expiring while relay token is still valid -> 401 upstream_auth_expired.
	up.listTasksErr = &api.APIError{
		StatusCode: http.StatusUnauthorized,
		Code:       "auth_expired",
		Message:    "upstream bearer secret_xt_jwt_should_not_echo expired",
	}
	_, err = client.ListTasks(context.Background(), "", "")
	if err == nil {
		t.Fatalf("expected upstream_auth_expired error")
	}
	if strings.Contains(err.Error(), "secret_xt_jwt_should_not_echo") {
		t.Fatalf("upstream error message leaked raw details: %v", err)
	}
	if !strings.Contains(err.Error(), "owner must re-authenticate") {
		t.Fatalf("expected clean owner re-auth message, got: %v", err)
	}
	up.listTasksErr = nil

	// Advance clock past relay token TTL -> 401 relay_token_expired.
	currentTime = currentTime.Add(2 * time.Hour)
	_, err = client.ListTasks(context.Background(), "", "")
	if err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expected relay_token_expired error, got %v", err)
	}
}

func TestRelayRemoteMCPScopedToolsOnly(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	up := &mockUpstream{
		tasks: []api.Task{{TaskID: "t_mcp_1", Status: "done", SavePath: "/Pushed Books/book.epub"}},
	}
	ts, store, devID, _ := newTestRelay(t, up, func() time.Time { return now })
	rawTok, _, err := store.Create("duet-mcp", devID, nil, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}

	callMCP := func(payload string) string {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+rawTok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 from /mcp, got %d: %s", resp.StatusCode, buf.String())
		}
		return buf.String()
	}

	// 1. tools/list exposes ONLY send_url, send_book, list_tasks — never login/whoami/list_devices.
	toolsBody := callMCP(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	for _, forbidden := range []string{`"login"`, `"whoami"`, `"list_devices"`, `"get_bookmarks"`, `"cancel_task"`} {
		if strings.Contains(toolsBody, forbidden) {
			t.Fatalf("scoped remote MCP must not expose %s: %s", forbidden, toolsBody)
		}
	}
	for _, required := range []string{`"send_url"`, `"send_book"`, `"list_tasks"`} {
		if !strings.Contains(toolsBody, required) {
			t.Fatalf("scoped remote MCP missing %s: %s", required, toolsBody)
		}
	}

	// 2. send_book with valid base64 EPUB succeeds.
	b64 := base64.StdEncoding.EncodeToString([]byte("PK\x03\x04mock"))
	res := callMCP(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"send_book","arguments":{"filename":"notes.epub","content_base64":"` + b64 + `"}}}`)
	if strings.Contains(res, `"isError":true`) || !strings.Contains(res, "task_file_1") {
		t.Fatalf("expected send_book success, got: %s", res)
	}

	// 3. Disallowed tool call (login) returns isError=true.
	denied := callMCP(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"login","arguments":{}}}`)
	var parsed struct {
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(denied), &parsed); err != nil || !parsed.Result.IsError {
		t.Fatalf("expected isError=true for disallowed login tool, got: %s", denied)
	}
}
