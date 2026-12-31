package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/ewijaya/xteink-cli/internal/api"
	"github.com/ewijaya/xteink-cli/internal/export"
	"github.com/ewijaya/xteink-cli/internal/version"
	"github.com/ewijaya/xteink-cli/internal/wallpaper"
)

const (
	serverName      = "xteink-cli"
	protocolVersion = "2024-11-05"
)

// Service defines the authenticated XT-Cloud operations exposed to MCP tools.
// Notice there is intentionally NO login tool so credentials stay out of agent chat.
type Service interface {
	WhoAmI(ctx context.Context) (*api.User, error)
	ListDevices(ctx context.Context) ([]api.Device, error)
	ResolveDevice(ctx context.Context, selector string) (*api.Device, error)
	PushFile(ctx context.Context, device *api.Device, localPath, overrideTo string, dryRun bool) (*api.PushResult, error)
	PushURL(ctx context.Context, device *api.Device, targetURL, savePath string, clean, summary bool) (*api.PushResult, error)
	PushText(ctx context.Context, device *api.Device, text, title, overrideTo string, dryRun bool) (*api.PushResult, error)
	ListTasks(ctx context.Context, device *api.Device, status, taskType string, page, pageSize int) (*api.TaskListResponse, error)
	CancelTask(ctx context.Context, taskID string, device *api.Device) error
	ListBooks(ctx context.Context, search string, finishedOnly bool) (*api.ReadingBooksResponse, error)
	GetBookmarks(ctx context.Context, bookQuery string, includeEmpty bool) (string, []api.Bookmark, error)
	ExportReading(ctx context.Context, bookFilter string, bookmarksOnly, includeEmpty bool) (*export.LibraryExport, error)
	PrepWallpaper(ctx context.Context, inputPath, outPath string, opts wallpaper.Options, send bool, device *api.Device, saveTo string) (map[string]any, error)
}

// Options configures MCP server restrictions.
type Options struct {
	ReadOnly bool
	AllowDir string
}

// Server implements a newline-delimited JSON-RPC 2.0 MCP stdio server.
type Server struct {
	svc  Service
	opts Options
}

// NewServer creates an MCP Server wrapping svc.
func NewServer(svc Service, opts Options) *Server {
	return &Server{svc: svc, opts: opts}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type toolResult struct {
	Content []contentItem `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

type contentItem struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ServeStdio reads JSON-RPC requests line-by-line from r and writes responses to w.
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	// Support large text payloads up to 10 MiB.
	scanner.Buffer(make([]byte, 64*1024), 10*1024*1024)
	enc := json.NewEncoder(w)

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
			})
			continue
		}
		resp := s.handle(ctx, req)
		if resp != nil {
			if err := enc.Encode(resp); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

func (s *Server) handle(ctx context.Context, req rpcRequest) *rpcResponse {
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"

	switch req.Method {
	case "initialize":
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": protocolVersion,
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    serverName,
					"version": version.Version,
				},
			},
		}
	case "notifications/initialized", "initialized":
		return nil
	case "ping":
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}
	case "tools/list":
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": s.tools(),
			},
		}
	case "tools/call":
		var params toolCallParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return &rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "invalid tools/call params: " + err.Error()},
			}
		}
		res := s.callTool(ctx, params.Name, params.Arguments)
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  res,
		}
	default:
		if isNotification {
			return nil
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: "method not found: " + req.Method},
		}
	}
}

func (s *Server) tools() []toolDefinition {
	list := []toolDefinition{
		{
			Name:        "whoami",
			Description: "Show the currently authenticated XTEINK XT-Cloud account. If unauthenticated, instruct the user to run `xteink login` in a terminal.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "list_devices",
			Description: "List XTEINK e-reader devices bound to the signed-in XT-Cloud account.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "list_tasks",
			Description: "List cloud delivery tasks for an XTEINK device.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"device":    map[string]any{"type": "string", "description": "Device ID, name, or alias (optional if only one device or a default is configured)."},
					"status":    map[string]any{"type": "string", "description": "Filter by status: pending, processing, done, failed, cancelled, retry."},
					"task_type": map[string]any{"type": "string", "description": "Filter by type: download, ebook_convert, url_plain_text."},
					"page":      map[string]any{"type": "integer", "description": "Page number (default 1)."},
					"page_size": map[string]any{"type": "integer", "description": "Items per page (default 20)."},
				},
			},
		},
		{
			Name:        "list_books",
			Description: "List books in the user's XT-Cloud reading library with progress percentage and reading duration.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"search":   map[string]any{"type": "string", "description": "Optional substring filter on book title."},
					"finished": map[string]any{"type": "boolean", "description": "Only return finished books."},
				},
			},
		},
		{
			Name:        "get_bookmarks",
			Description: "Fetch bookmarks and text excerpts for a specific book (or list bookmarked books when book is omitted).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"book":          map[string]any{"type": "string", "description": "Book title or substring query."},
					"include_empty": map[string]any{"type": "boolean", "description": "Include location-only bookmarks without excerpt text."},
				},
			},
		},
		{
			Name:        "export_reading",
			Description: "Export reading progress and bookmarks as Markdown or structured JSON.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"format":         map[string]any{"type": "string", "description": "md (default) or json."},
					"book":           map[string]any{"type": "string", "description": "Optional book title substring filter."},
					"bookmarks_only": map[string]any{"type": "boolean", "description": "Only include books that have bookmarks."},
					"include_empty":  map[string]any{"type": "boolean", "description": "Include location-only bookmarks."},
				},
			},
		},
	}

	if !s.opts.ReadOnly {
		list = append(list,
			toolDefinition{
				Name:        "prep_wallpaper",
				Description: "Resize, dither, and encode an image into native XTEINK .xth (4-level) or .xtg (1-bit) wallpaper format, optionally pushing it to the reader.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":        map[string]any{"type": "string", "description": "Local input image path (PNG, JPG, GIF, BMP, WebP)."},
						"out":         map[string]any{"type": "string", "description": "Optional output file path."},
						"format":      map[string]any{"type": "string", "description": "xth (default), xtg, png, bmp, or jpg."},
						"fit":         map[string]any{"type": "string", "description": "cover (default), contain, or stretch."},
						"dither_algo": map[string]any{"type": "string", "description": "floyd (default) or atkinson."},
						"send":        map[string]any{"type": "boolean", "description": "Push the prepared wallpaper directly to the device."},
						"device":      map[string]any{"type": "string", "description": "Target device ID, name, or alias when send=true."},
						"to":          map[string]any{"type": "string", "description": "Optional save path on device."},
					},
					"required": []string{"path"},
				},
			},
			toolDefinition{
				Name:        "send_file",
				Description: "Upload a local e-book, image, font, or app file to XT-Cloud and queue it for delivery to an XTEINK device.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":    map[string]any{"type": "string", "description": "Absolute or relative local file path."},
						"device":  map[string]any{"type": "string", "description": "Target device ID, name, or alias."},
						"to":      map[string]any{"type": "string", "description": "Optional save directory or file path on the reader (e.g. /Pushed Books)."},
						"dry_run": map[string]any{"type": "boolean", "description": "Preview metadata and target path without uploading."},
					},
					"required": []string{"path"},
				},
			},
			toolDefinition{
				Name:        "send_url",
				Description: "Extract the readable text of a web page via XT-Cloud and queue it to an XTEINK device.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"url":     map[string]any{"type": "string", "description": "HTTP(S) URL of the web page to extract."},
						"device":  map[string]any{"type": "string", "description": "Target device ID, name, or alias."},
						"to":      map[string]any{"type": "string", "description": "Optional save path on the reader."},
						"clean":   map[string]any{"type": "boolean", "description": "Enable reader-mode text cleaning (default true)."},
						"summary": map[string]any{"type": "boolean", "description": "Include AI summary (default false)."},
					},
					"required": []string{"url"},
				},
			},
			toolDefinition{
				Name:        "send_text",
				Description: "Send plain text notes or excerpts as a UTF-8 .txt file to an XTEINK device.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"text":    map[string]any{"type": "string", "description": "Text content to send."},
						"title":   map[string]any{"type": "string", "description": "Optional title used for the .txt filename."},
						"device":  map[string]any{"type": "string", "description": "Target device ID, name, or alias."},
						"to":      map[string]any{"type": "string", "description": "Optional save directory or file path on the reader."},
						"dry_run": map[string]any{"type": "boolean", "description": "Preview metadata without uploading."},
					},
					"required": []string{"text"},
				},
			},
			toolDefinition{
				Name:        "cancel_task",
				Description: "Cancel or delete a cloud delivery task by task ID.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"task_id": map[string]any{"type": "string", "description": "Task ID to cancel/delete."},
						"device":  map[string]any{"type": "string", "description": "Target device ID, name, or alias."},
					},
					"required": []string{"task_id"},
				},
			},
		)
	}
	return list
}

func (s *Server) callTool(ctx context.Context, name string, rawArgs json.RawMessage) toolResult {
	if len(rawArgs) == 0 {
		rawArgs = json.RawMessage(`{}`)
	}

	switch name {
	case "whoami":
		u, err := s.svc.WhoAmI(ctx)
		if err != nil {
			return errResult(err)
		}
		return jsonResult(u)

	case "list_devices":
		devs, err := s.svc.ListDevices(ctx)
		if err != nil {
			return errResult(err)
		}
		return jsonResult(map[string]any{"devices": devs, "count": len(devs)})

	case "list_tasks":
		var args struct {
			Device   string `json:"device"`
			Status   string `json:"status"`
			TaskType string `json:"task_type"`
			Page     int    `json:"page"`
			PageSize int    `json:"page_size"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errResult(err)
		}
		dev, err := s.svc.ResolveDevice(ctx, args.Device)
		if err != nil {
			return errResult(err)
		}
		if args.Page <= 0 {
			args.Page = 1
		}
		if args.PageSize <= 0 {
			args.PageSize = 20
		}
		res, err := s.svc.ListTasks(ctx, dev, args.Status, args.TaskType, args.Page, args.PageSize)
		if err != nil {
			return errResult(err)
		}
		return jsonResult(res)

	case "send_file":
		if s.opts.ReadOnly {
			return errResult(errors.New("server is running in --read-only mode"))
		}
		var args struct {
			Path   string `json:"path"`
			Device string `json:"device"`
			To     string `json:"to"`
			DryRun bool   `json:"dry_run"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errResult(err)
		}
		if strings.TrimSpace(args.Path) == "" {
			return errResult(errors.New("path is required"))
		}
		if err := s.checkAllowDir(args.Path); err != nil {
			return errResult(err)
		}
		dev, err := s.svc.ResolveDevice(ctx, args.Device)
		if err != nil {
			return errResult(err)
		}
		res, err := s.svc.PushFile(ctx, dev, args.Path, args.To, args.DryRun)
		if err != nil {
			return errResult(err)
		}
		return jsonResult(res)

	case "send_url":
		if s.opts.ReadOnly {
			return errResult(errors.New("server is running in --read-only mode"))
		}
		var args struct {
			URL     string `json:"url"`
			Device  string `json:"device"`
			To      string `json:"to"`
			Clean   *bool  `json:"clean"`
			Summary bool   `json:"summary"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errResult(err)
		}
		if strings.TrimSpace(args.URL) == "" {
			return errResult(errors.New("url is required"))
		}
		clean := true
		if args.Clean != nil {
			clean = *args.Clean
		}
		dev, err := s.svc.ResolveDevice(ctx, args.Device)
		if err != nil {
			return errResult(err)
		}
		res, err := s.svc.PushURL(ctx, dev, args.URL, args.To, clean, args.Summary)
		if err != nil {
			return errResult(err)
		}
		return jsonResult(res)

	case "send_text":
		if s.opts.ReadOnly {
			return errResult(errors.New("server is running in --read-only mode"))
		}
		var args struct {
			Text   string `json:"text"`
			Title  string `json:"title"`
			Device string `json:"device"`
			To     string `json:"to"`
			DryRun bool   `json:"dry_run"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errResult(err)
		}
		if strings.TrimSpace(args.Text) == "" {
			return errResult(errors.New("text is required"))
		}
		dev, err := s.svc.ResolveDevice(ctx, args.Device)
		if err != nil {
			return errResult(err)
		}
		res, err := s.svc.PushText(ctx, dev, args.Text, args.Title, args.To, args.DryRun)
		if err != nil {
			return errResult(err)
		}
		return jsonResult(res)

	case "cancel_task":
		if s.opts.ReadOnly {
			return errResult(errors.New("server is running in --read-only mode"))
		}
		var args struct {
			TaskID string `json:"task_id"`
			Device string `json:"device"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errResult(err)
		}
		if strings.TrimSpace(args.TaskID) == "" {
			return errResult(errors.New("task_id is required"))
		}
		dev, err := s.svc.ResolveDevice(ctx, args.Device)
		if err != nil {
			return errResult(err)
		}
		if err := s.svc.CancelTask(ctx, args.TaskID, dev); err != nil {
			return errResult(err)
		}
		return jsonResult(map[string]any{"cancelled": true, "task_id": args.TaskID, "at": time.Now().UTC().Format(time.RFC3339)})

	case "list_books":
		var args struct {
			Search   string `json:"search"`
			Finished bool   `json:"finished"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errResult(err)
		}
		res, err := s.svc.ListBooks(ctx, args.Search, args.Finished)
		if err != nil {
			return errResult(err)
		}
		return jsonResult(res)

	case "get_bookmarks":
		var args struct {
			Book         string `json:"book"`
			IncludeEmpty bool   `json:"include_empty"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errResult(err)
		}
		bookName, items, err := s.svc.GetBookmarks(ctx, args.Book, args.IncludeEmpty)
		if err != nil {
			return errResult(err)
		}
		return jsonResult(map[string]any{"book_name": bookName, "count": len(items), "bookmarks": items})

	case "export_reading":
		var args struct {
			Format        string `json:"format"`
			Book          string `json:"book"`
			BookmarksOnly bool   `json:"bookmarks_only"`
			IncludeEmpty  bool   `json:"include_empty"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errResult(err)
		}
		lib, err := s.svc.ExportReading(ctx, args.Book, args.BookmarksOnly, args.IncludeEmpty)
		if err != nil {
			return errResult(err)
		}
		if strings.EqualFold(args.Format, "json") {
			return jsonResult(lib)
		}
		return toolResult{Content: []contentItem{{Type: "text", Text: export.RenderMarkdown(lib)}}}

	case "prep_wallpaper":
		if s.opts.ReadOnly {
			return errResult(errors.New("server is running in --read-only mode"))
		}
		var args struct {
			Path       string `json:"path"`
			Out        string `json:"out"`
			Format     string `json:"format"`
			Fit        string `json:"fit"`
			DitherAlgo string `json:"dither_algo"`
			Send       bool   `json:"send"`
			Device     string `json:"device"`
			To         string `json:"to"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errResult(err)
		}
		if strings.TrimSpace(args.Path) == "" {
			return errResult(errors.New("path is required"))
		}
		if err := s.checkAllowDir(args.Path); err != nil {
			return errResult(err)
		}
		var dev *api.Device
		if args.Send {
			var dErr error
			dev, dErr = s.svc.ResolveDevice(ctx, args.Device)
			if dErr != nil {
				return errResult(dErr)
			}
		}
		opts := wallpaper.DefaultOptions()
		if args.Format != "" {
			opts.Format = args.Format
		}
		if args.Fit != "" {
			opts.Fit = args.Fit
		}
		if args.DitherAlgo != "" {
			opts.DitherAlgo = args.DitherAlgo
		}
		if dev != nil && dev.ScreenWidth > 0 && dev.ScreenHeight > 0 {
			opts.Width = dev.ScreenWidth
			opts.Height = dev.ScreenHeight
		}
		res, err := s.svc.PrepWallpaper(ctx, args.Path, args.Out, opts, args.Send, dev, args.To)
		if err != nil {
			return errResult(err)
		}
		return jsonResult(res)

	default:
		return errResult(fmt.Errorf("unknown tool %q", name))
	}
}

func (s *Server) checkAllowDir(targetPath string) error {
	if strings.TrimSpace(s.opts.AllowDir) == "" {
		return nil
	}
	root, err := filepath.Abs(s.opts.AllowDir)
	if err != nil {
		return fmt.Errorf("resolve allow-dir: %w", err)
	}
	if evalRoot, err := filepath.EvalSymlinks(root); err == nil {
		root = evalRoot
	}
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return fmt.Errorf("resolve file path: %w", err)
	}
	if evalTarget, err := filepath.EvalSymlinks(absTarget); err == nil {
		absTarget = evalTarget
	}
	rel, err := filepath.Rel(root, absTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("file %q is outside --allow-dir %q", targetPath, root)
	}
	return nil
}

func jsonResult(v any) toolResult {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return errResult(err)
	}
	return toolResult{
		Content: []contentItem{{Type: "text", Text: string(b)}},
	}
}

func errResult(err error) toolResult {
	return toolResult{
		IsError: true,
		Content: []contentItem{{Type: "text", Text: err.Error()}},
	}
}
