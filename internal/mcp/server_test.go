package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ewijaya/xteink-cli/internal/api"
	"github.com/ewijaya/xteink-cli/internal/export"
	"github.com/ewijaya/xteink-cli/internal/wallpaper"
)

type fakeService struct {
	sentFiles []string
}

func (f *fakeService) WhoAmI(ctx context.Context) (*api.User, error) {
	return &api.User{ID: "u1", Nickname: "tester", UserNumber: 7}, nil
}

func (f *fakeService) ListDevices(ctx context.Context) ([]api.Device, error) {
	return []api.Device{{DeviceID: "DEV_1", ModelName: "XTEINK X4Pro"}}, nil
}

func (f *fakeService) ResolveDevice(ctx context.Context, selector string) (*api.Device, error) {
	return &api.Device{DeviceID: "DEV_1", ModelName: "XTEINK X4Pro"}, nil
}

func (f *fakeService) PushFile(ctx context.Context, device *api.Device, localPath, overrideTo string, dryRun bool) (*api.PushResult, error) {
	f.sentFiles = append(f.sentFiles, localPath)
	return &api.PushResult{Kind: "file", DeviceID: device.DeviceID, SavePath: "/Pushed Books/test.epub", Status: "queued", TaskID: "t1"}, nil
}

func (f *fakeService) PushURL(ctx context.Context, device *api.Device, targetURL, savePath string, clean, summary bool) (*api.PushResult, error) {
	return &api.PushResult{Kind: "url", DeviceID: device.DeviceID, SavePath: "/Pushed Books/Web", Status: "queued", TaskID: "t2"}, nil
}

func (f *fakeService) PushText(ctx context.Context, device *api.Device, text, title, overrideTo string, dryRun bool) (*api.PushResult, error) {
	return &api.PushResult{Kind: "text", DeviceID: device.DeviceID, SavePath: "/Pushed Books/note.txt", Status: "queued", TaskID: "t3"}, nil
}

func (f *fakeService) ListTasks(ctx context.Context, device *api.Device, status, taskType string, page, pageSize int) (*api.TaskListResponse, error) {
	return &api.TaskListResponse{Success: true, Tasks: []api.Task{}, Total: 0}, nil
}

func (f *fakeService) CancelTask(ctx context.Context, taskID string, device *api.Device) error {
	return nil
}

func (f *fakeService) ListBooks(ctx context.Context, search string, finishedOnly bool) (*api.ReadingBooksResponse, error) {
	return &api.ReadingBooksResponse{
		Success: true,
		Total:   1,
		Books:   []api.ReadingBook{{BookName: "Dune.epub", ProgressPercent: 42, DurationSeconds: 3600}},
	}, nil
}

func (f *fakeService) GetBookmarks(ctx context.Context, bookQuery string, includeEmpty bool) (string, []api.Bookmark, error) {
	return "Dune.epub", []api.Bookmark{{ID: "b1", ChapterTitle: "Ch 1", Content: "Fear is the mind-killer."}}, nil
}

func (f *fakeService) ExportReading(ctx context.Context, bookFilter string, bookmarksOnly, includeEmpty bool) (*export.LibraryExport, error) {
	return &export.LibraryExport{TotalBooks: 1, TotalBookmarks: 1}, nil
}

func (f *fakeService) PrepWallpaper(ctx context.Context, inputPath, outPath string, opts wallpaper.Options, send bool, device *api.Device, saveTo string) (map[string]any, error) {
	return map[string]any{"output": outPath, "format": opts.Format, "width": opts.Width, "height": opts.Height}, nil
}

func TestMCPToolsAndSecurityBoundaries(t *testing.T) {
	allowedDir := t.TempDir()
	allowedFile := filepath.Join(allowedDir, "ok.epub")
	if err := os.WriteFile(allowedFile, []byte("epub"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}

	svc := &fakeService{}
	srv := NewServer(svc, Options{AllowDir: allowedDir})

	reqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"send_file","arguments":{"path":"` + filepath.ToSlash(outsideFile) + `"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"send_file","arguments":{"path":"` + filepath.ToSlash(allowedFile) + `"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.ServeStdio(context.Background(), strings.NewReader(reqs), &out); err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 JSON-RPC responses, got %d: %s", len(lines), out.String())
	}

	// Ensure no login tool is exposed.
	if strings.Contains(lines[1], `"login"`) {
		t.Fatalf("MCP tools/list must never expose a login tool: %s", lines[1])
	}

	// Request 3 (outside --allow-dir) must return isError=true.
	var r3 struct {
		Result toolResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &r3); err != nil {
		t.Fatal(err)
	}
	if !r3.Result.IsError {
		t.Fatalf("expected allow-dir rejection for outside file, got: %s", lines[2])
	}

	// Request 4 (inside --allow-dir) must succeed.
	var r4 struct {
		Result toolResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[3]), &r4); err != nil {
		t.Fatal(err)
	}
	if r4.Result.IsError || len(svc.sentFiles) != 1 {
		t.Fatalf("expected allowed file send to succeed, got: %s", lines[3])
	}
}

func TestMCPReadOnlyHidesWriteTools(t *testing.T) {
	srv := NewServer(&fakeService{}, Options{ReadOnly: true})
	reqs := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"send_text","arguments":{"text":"hi"}}}` + "\n"

	var out bytes.Buffer
	if err := srv.ServeStdio(context.Background(), strings.NewReader(reqs), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if strings.Contains(lines[0], "send_file") || strings.Contains(lines[0], "cancel_task") {
		t.Fatalf("read-only mode should not advertise write tools: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"isError":true`) {
		t.Fatalf("read-only mode should reject send_text: %s", lines[1])
	}
}
