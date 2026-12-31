package api

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLoginAndHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/login" || r.Method != http.MethodPost {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Request-Source") != "web" {
			t.Fatalf("missing Request-Source header")
		}
		if r.Header.Get("Authorization") != "" {
			t.Fatalf("login should not send Authorization header")
		}
		var req LoginRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if req.Username != "alice@example.com" || req.Password != "s3cret" {
			t.Fatalf("unexpected credentials: %+v", req)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "tok_123",
			"refresh_token": "ref_456",
			"user": map[string]any{
				"id":          "u1",
				"user_number": 42,
				"nickname":    "alice",
				"email":       "alice@example.com",
			},
		})
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "")
	resp, err := c.Login(context.Background(), "alice@example.com", "s3cret")
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}
	if resp.EffectiveToken() != "tok_123" || resp.RefreshToken != "ref_456" {
		t.Fatalf("unexpected login response: %+v", resp)
	}
	if resp.User == nil || resp.User.Nickname != "alice" {
		t.Fatalf("unexpected user: %+v", resp.User)
	}
}

func TestPushBytesFullOSSFlow(t *testing.T) {
	fileData := []byte("hello xteink reader!")
	sum := md5.Sum(fileData)
	expectedMD5 := hex.EncodeToString(sum[:])

	var ossCalled, cbCalled, taskCalled bool

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/upload/signature":
			if r.Header.Get("Authorization") != "Bearer tok_abc" {
				t.Fatalf("bad auth header: %q", r.Header.Get("Authorization"))
			}
			if r.Header.Get("Device-Id") != "13800308_DEV" {
				t.Fatalf("bad Device-Id header: %q", r.Header.Get("Device-Id"))
			}
			if r.Header.Get("Device-Type") != "ESP32S3_X4_TL" {
				t.Fatalf("bad Device-Type header: %q", r.Header.Get("Device-Type"))
			}
			var req UploadSignatureRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatal(err)
			}
			if req.FileMD5 != expectedMD5 || req.Prefix != "uploads/book" || req.FileSize != int64(len(fileData)) {
				t.Fatalf("unexpected signature request: %+v", req)
			}
			_ = json.NewEncoder(w).Encode(UploadSignatureResponse{
				Success:       true,
				InstantUpload: false,
				Host:          srv.URL + "/oss-upload",
				Key:           "uploads/book/test.txt",
				Policy:        "base64policy",
				AccessKeyID:   "LTAI_TEST",
				Signature:     "sig_xyz",
				ContentType:   "text/plain",
				DownloadURL:   "https://cdn.example.com/uploads/book/test.txt",
			})

		case "/oss-upload":
			ossCalled = true
			mr, err := r.MultipartReader()
			if err != nil {
				t.Fatalf("multipart reader: %v", err)
			}
			var names []string
			for {
				p, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				names = append(names, p.FormName())
				if p.FormName() == "file" {
					got, _ := io.ReadAll(p)
					if string(got) != string(fileData) {
						t.Fatalf("oss file content mismatch: %q", string(got))
					}
				}
			}
			if len(names) == 0 || names[len(names)-1] != "file" {
				t.Fatalf("OSS requires file part last; got field order: %v", names)
			}
			w.WriteHeader(http.StatusNoContent)

		case "/api/v1/upload/callback":
			cbCalled = true
			_ = json.NewEncoder(w).Encode(UploadCallbackResponse{
				Success:     true,
				DownloadURL: "https://cdn.example.com/uploads/book/test.txt",
			})

		case "/api/v1/device/tasks":
			taskCalled = true
			var req CreateDeviceTaskRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatal(err)
			}
			if req.DeviceID != "13800308_DEV" || req.SavePath != "/Pushed Books/note.txt" {
				t.Fatalf("unexpected task payload: %+v", req)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"task": map[string]any{
					"task_id":   "task_999",
					"status":    "pending",
					"save_path": req.SavePath,
					"device_id": req.DeviceID,
				},
			})

		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok_abc")
	dev := &Device{
		ID:         "uuid-1",
		DeviceID:   "13800308_DEV",
		DeviceType: "ESP32S3_X4_TL",
		ModelName:  "XTEINK X4Pro",
	}

	res, err := c.PushBytes(context.Background(), PushBytesOptions{
		Device:   dev,
		Filename: "note.txt",
		Data:     fileData,
		Kind:     "text",
	})
	if err != nil {
		t.Fatalf("PushBytes failed: %v", err)
	}
	if !ossCalled || !cbCalled || !taskCalled {
		t.Fatalf("expected all 3 downstream stages (oss=%v cb=%v task=%v)", ossCalled, cbCalled, taskCalled)
	}
	if res.TaskID != "task_999" || res.SavePath != "/Pushed Books/note.txt" || res.InstantUpload {
		t.Fatalf("unexpected PushResult: %+v", res)
	}
}

func TestPushBytesInstantUploadSkipsOSS(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/upload/signature":
			_ = json.NewEncoder(w).Encode(UploadSignatureResponse{
				Success:       true,
				InstantUpload: true,
				DownloadURL:   "https://cdn.example.com/instant/book.epub",
			})
		case "/api/v1/device/tasks":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"task_id":   "task_fast",
				"status":    "pending",
				"save_path": "/Pushed Books/book.epub",
			})
		default:
			t.Fatalf("unexpected request during instant_upload: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok_abc")
	dev := &Device{DeviceID: "DEV_1", DeviceType: "ESP32S3_X4_TL", ModelName: "X4Pro"}

	res, err := c.PushBytes(context.Background(), PushBytesOptions{
		Device:   dev,
		Filename: "book.epub",
		Data:     []byte("PK\x03\x04epub"),
	})
	if err != nil {
		t.Fatalf("PushBytes instant failed: %v", err)
	}
	if !res.InstantUpload || res.TaskID != "task_fast" {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestPushURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/ai/url_plain_text_and_submit" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		var req URLImportRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if req.URL != "https://example.com/post" || !req.EnableClean || req.EnableSummary {
			t.Fatalf("unexpected url request: %+v", req)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"data": map[string]any{
				"task_id":   "url_task_1",
				"status":    "pending",
				"save_path": req.DeviceSavePath,
			},
		})
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok_abc")
	dev := &Device{DeviceID: "DEV_1", DeviceType: "ESP32S3_X4_TL", ModelName: "X4Pro"}
	res, err := c.PushURL(context.Background(), dev, "https://example.com/post", "/Pushed Books/Web_2026-12-31", true, false)
	if err != nil {
		t.Fatalf("PushURL failed: %v", err)
	}
	if res.TaskID != "url_task_1" || res.Kind != "url" {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestRouteAndSavePath(t *testing.T) {
	cases := []struct {
		file     string
		override string
		wantDir  string
		wantPref string
		wantSave string
	}{
		{"dune.epub", "", "/Pushed Books", "uploads/book", "/Pushed Books/dune.epub"},
		{"cover.png", "", "/Pushed Images", "uploads/image", "/Pushed Images/cover.png"},
		{"serif.ttf", "", "/Pushed Fonts", "uploads/font", "/Pushed Fonts/serif.ttf"},
		{"timer.xtapp", "", "/Pushed Apps", "uploads/book", "/Pushed Apps/timer.xtapp"},
		{"dune.epub", "/Reading", "/Pushed Books", "uploads/book", "/Reading/dune.epub"},
		{"dune.epub", "/Reading/custom.epub", "/Pushed Books", "uploads/book", "/Reading/custom.epub"},
	}
	for _, tc := range cases {
		route := RouteForFilename(tc.file)
		if route.DefaultDir != tc.wantDir || route.Prefix != tc.wantPref {
			t.Errorf("RouteForFilename(%q) = %+v, want dir=%q pref=%q", tc.file, route, tc.wantDir, tc.wantPref)
		}
		gotSave := ResolveSavePath(tc.file, route, tc.override)
		if gotSave != tc.wantSave {
			t.Errorf("ResolveSavePath(%q, %q) = %q, want %q", tc.file, tc.override, gotSave, tc.wantSave)
		}
	}
}

func TestTokenRedactionInVerboseLogs(t *testing.T) {
	var logs strings.Builder
	c := NewClient("https://api-prod.xteink.cc", "super_secret_jwt_token")
	c.Verbose = true
	c.LogWriter = &logs
	c.logf("Authorization: Bearer %s", "super_secret_jwt_token")
	if strings.Contains(logs.String(), "super_secret_jwt_token") {
		t.Fatalf("token leaked into verbose logs: %s", logs.String())
	}
}
