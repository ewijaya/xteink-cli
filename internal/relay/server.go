package relay

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ewijaya/xteink-cli/internal/api"
	"github.com/ewijaya/xteink-cli/internal/version"
)

// Upstream abstracts the private XT-Cloud operations invoked by the VPS relay.
// Notice it exposes ONLY push + task-list operations (no auth/profile/library/delete).
type Upstream interface {
	PushBytes(ctx context.Context, opts api.PushBytesOptions) (*api.PushResult, error)
	PushURL(ctx context.Context, device *api.Device, targetURL, savePath string, clean, summary bool) (*api.PushResult, error)
	ListTasks(ctx context.Context, opts api.TaskListOptions) (*api.TaskListResponse, error)
}

// Config configures the strictly scoped HTTP + Remote MCP relay server.
type Config struct {
	PinnedDevice      *api.Device
	Tokens            *TokenStore
	Upstream          Upstream
	AllowedExtensions []string // lowercase without dot, e.g. ["epub", "txt", "xtcz"]
	MaxUploadBytes    int64    // default 50 MiB
	RequestsPerMinute int      // default 20
	Now               func() time.Time
	LogWriter         io.Writer
}

// SafeTask is a credential- and internal-URL-free task status projection.
type SafeTask struct {
	TaskID       string `json:"task_id"`
	Status       string `json:"status"`
	TaskType     string `json:"task_type,omitempty"`
	SavePath     string `json:"save_path,omitempty"`
	DeviceID     string `json:"device_id,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
	CreatedAt    any    `json:"created_at,omitempty"`
}

// SafePushResponse is the minimal response returned after queueing a book or URL.
type SafePushResponse struct {
	Kind       string `json:"kind"`
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name,omitempty"`
	Filename   string `json:"filename,omitempty"`
	SavePath   string `json:"save_path"`
	Status     string `json:"status"`
	TaskID     string `json:"task_id,omitempty"`
}

// Server serves the scoped REST API and Streamable HTTP Remote MCP endpoint (/mcp).
type Server struct {
	cfg        Config
	allowedExt map[string]bool
	limiter    *rateLimiter
}

// NewServer constructs a validated scoped relay server.
func NewServer(cfg Config) (*Server, error) {
	if cfg.PinnedDevice == nil || cfg.PinnedDevice.CanonicalID() == "" {
		return nil, errors.New("relay server requires a pinned device_id")
	}
	if cfg.Tokens == nil {
		return nil, errors.New("relay server requires a TokenStore")
	}
	if cfg.Upstream == nil {
		return nil, errors.New("relay server requires an Upstream client")
	}
	if len(cfg.AllowedExtensions) == 0 {
		cfg.AllowedExtensions = []string{"epub", "txt", "xtcz"}
	}
	if cfg.MaxUploadBytes <= 0 {
		cfg.MaxUploadBytes = 50 << 20
	}
	if cfg.RequestsPerMinute <= 0 {
		cfg.RequestsPerMinute = 20
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	extMap := make(map[string]bool, len(cfg.AllowedExtensions))
	for _, e := range cfg.AllowedExtensions {
		e = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(e), "."))
		if e != "" {
			extMap[e] = true
		}
	}
	return &Server{
		cfg:        cfg,
		allowedExt: extMap,
		limiter:    newRateLimiter(cfg.RequestsPerMinute, time.Minute),
	}, nil
}

// ServeHTTP dispatches ONLY the allowlisted scoped endpoints.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Minimal unauthenticated health probe (leaks zero account/device/secret data).
	if r.URL.Path == "/healthz" && r.Method == http.MethodGet {
		writeRelayOK(w, http.StatusOK, map[string]any{"healthy": true})
		return
	}

	// Reject any unknown route before auth or after auth with explicit 404/403.
	switch {
	case r.URL.Path == "/v1/send/file" && r.Method == http.MethodPost:
		rec, ok := s.authenticate(w, r, ScopeSend)
		if !ok {
			return
		}
		s.handleSendFile(w, r, rec)
	case r.URL.Path == "/v1/send/url" && r.Method == http.MethodPost:
		rec, ok := s.authenticate(w, r, ScopeSend)
		if !ok {
			return
		}
		s.handleSendURL(w, r, rec)
	case r.URL.Path == "/v1/tasks" && r.Method == http.MethodGet:
		rec, ok := s.authenticate(w, r, ScopeTasksRead)
		if !ok {
			return
		}
		s.handleListTasks(w, r, rec)
	case strings.HasPrefix(r.URL.Path, "/v1/tasks/") && r.Method == http.MethodGet:
		rec, ok := s.authenticate(w, r, ScopeTasksRead)
		if !ok {
			return
		}
		taskID := strings.TrimPrefix(r.URL.Path, "/v1/tasks/")
		s.handleGetTask(w, r, rec, taskID)
	case r.URL.Path == "/mcp" && r.Method == http.MethodPost:
		rec, ok := s.authenticate(w, r, "")
		if !ok {
			return
		}
		s.handleRemoteMCP(w, r, rec)
	default:
		writeRelayErr(w, http.StatusNotFound, "not_found", "endpoint not allowed on scoped relay")
	}
}

func (s *Server) authenticate(w http.ResponseWriter, r *http.Request, requiredScope string) (*TokenRecord, bool) {
	authHdr := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(authHdr, "Bearer ") {
		writeRelayErr(w, http.StatusUnauthorized, "relay_token_missing", "missing Bearer relay token")
		return nil, false
	}
	rawTok := strings.TrimSpace(strings.TrimPrefix(authHdr, "Bearer "))
	now := s.cfg.Now()
	rec, err := s.cfg.Tokens.Verify(rawTok, now)
	if err != nil {
		switch {
		case errors.Is(err, ErrTokenRevoked):
			writeRelayErr(w, http.StatusUnauthorized, "relay_token_revoked", "relay token has been revoked")
		case errors.Is(err, ErrTokenExpired):
			writeRelayErr(w, http.StatusUnauthorized, "relay_token_expired", "relay token has expired")
		default:
			writeRelayErr(w, http.StatusUnauthorized, "relay_token_invalid", "invalid relay token")
		}
		return nil, false
	}
	// Token MUST match the server's pinned device.
	if rec.DeviceID != s.cfg.PinnedDevice.CanonicalID() {
		writeRelayErr(w, http.StatusForbidden, "device_mismatch", "relay token is not authorized for this pinned device")
		return nil, false
	}
	if requiredScope != "" && !rec.HasScope(requiredScope) {
		writeRelayErr(w, http.StatusForbidden, "insufficient_scope", "relay token lacks required scope: "+requiredScope)
		return nil, false
	}
	if !s.limiter.Allow(rec.ID, now) {
		writeRelayErr(w, http.StatusTooManyRequests, "rate_limited", "rate limit exceeded")
		return nil, false
	}
	return rec, true
}

func (s *Server) handleSendFile(w http.ResponseWriter, r *http.Request, rec *TokenRecord) {
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxUploadBytes+(1<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeRelayErr(w, http.StatusBadRequest, "invalid_multipart", "failed to parse multipart upload (check max size)")
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	if reqDev := strings.TrimSpace(r.FormValue("device_id")); reqDev != "" && reqDev != s.cfg.PinnedDevice.CanonicalID() {
		writeRelayErr(w, http.StatusForbidden, "device_mismatch", "target device is pinned on this relay")
		return
	}

	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeRelayErr(w, http.StatusBadRequest, "missing_file", "multipart field 'file' is required")
		return
	}
	defer file.Close()

	filename := api.SanitizeFilename(hdr.Filename)
	if err := s.checkAllowedExtension(filename); err != nil {
		writeRelayErr(w, http.StatusForbidden, "disallowed_extension", err.Error())
		return
	}

	data, err := io.ReadAll(io.LimitReader(file, s.cfg.MaxUploadBytes+1))
	if err != nil {
		writeRelayErr(w, http.StatusBadRequest, "read_failed", "failed to read uploaded file")
		return
	}
	if int64(len(data)) > s.cfg.MaxUploadBytes {
		writeRelayErr(w, http.StatusRequestEntityTooLarge, "file_too_large", fmt.Sprintf("file exceeds maximum size (%d bytes)", s.cfg.MaxUploadBytes))
		return
	}

	saveTo := strings.TrimSpace(r.FormValue("to"))
	res, err := s.cfg.Upstream.PushBytes(r.Context(), api.PushBytesOptions{
		Device:     s.cfg.PinnedDevice,
		Filename:   filename,
		Data:       data,
		Kind:       "file",
		OverrideTo: saveTo,
	})
	if err != nil {
		s.writeUpstreamError(w, err)
		return
	}
	s.logf("relay send_file token=%s device=%s file=%s task=%s", rec.ID, s.cfg.PinnedDevice.CanonicalID(), res.Filename, res.TaskID)
	writeRelayOK(w, http.StatusOK, toSafePushResponse(res))
}

func (s *Server) handleSendURL(w http.ResponseWriter, r *http.Request, rec *TokenRecord) {
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	var req struct {
		URL      string `json:"url"`
		DeviceID string `json:"device_id,omitempty"`
		To       string `json:"to,omitempty"`
		Clean    *bool  `json:"clean,omitempty"`
		Summary  bool   `json:"summary,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeRelayErr(w, http.StatusBadRequest, "invalid_json", "invalid JSON request body")
		return
	}
	if req.DeviceID != "" && req.DeviceID != s.cfg.PinnedDevice.CanonicalID() {
		writeRelayErr(w, http.StatusForbidden, "device_mismatch", "target device is pinned on this relay")
		return
	}
	if err := ValidatePublicHTTPURL(req.URL); err != nil {
		writeRelayErr(w, http.StatusBadRequest, "invalid_url", err.Error())
		return
	}
	clean := true
	if req.Clean != nil {
		clean = *req.Clean
	}
	res, err := s.cfg.Upstream.PushURL(r.Context(), s.cfg.PinnedDevice, strings.TrimSpace(req.URL), strings.TrimSpace(req.To), clean, req.Summary)
	if err != nil {
		s.writeUpstreamError(w, err)
		return
	}
	s.logf("relay send_url token=%s device=%s task=%s", rec.ID, s.cfg.PinnedDevice.CanonicalID(), res.TaskID)
	writeRelayOK(w, http.StatusOK, toSafePushResponse(res))
}

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request, rec *TokenRecord) {
	if reqDev := strings.TrimSpace(r.URL.Query().Get("device_id")); reqDev != "" && reqDev != s.cfg.PinnedDevice.CanonicalID() {
		writeRelayErr(w, http.StatusForbidden, "device_mismatch", "target device is pinned on this relay")
		return
	}
	resp, err := s.cfg.Upstream.ListTasks(r.Context(), api.TaskListOptions{
		Device:   s.cfg.PinnedDevice,
		Status:   strings.TrimSpace(r.URL.Query().Get("status")),
		TaskType: strings.TrimSpace(r.URL.Query().Get("task_type")),
		Page:     1,
		PageSize: 30,
	})
	if err != nil {
		s.writeUpstreamError(w, err)
		return
	}
	safe := make([]SafeTask, 0, len(resp.Tasks))
	for _, t := range resp.Tasks {
		safe = append(safe, toSafeTask(t))
	}
	s.logf("relay list_tasks token=%s device=%s count=%d", rec.ID, s.cfg.PinnedDevice.CanonicalID(), len(safe))
	writeRelayOK(w, http.StatusOK, map[string]any{
		"device_id":        s.cfg.PinnedDevice.CanonicalID(),
		"device_name":      s.cfg.PinnedDevice.DisplayName(),
		"total":            resp.Total,
		"total_pending":    resp.TotalPending,
		"total_processing": resp.TotalProcessing,
		"total_done":       resp.TotalDone,
		"tasks":            safe,
	})
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request, rec *TokenRecord, taskID string) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" || strings.Contains(taskID, "/") {
		writeRelayErr(w, http.StatusBadRequest, "invalid_task_id", "invalid task_id")
		return
	}
	resp, err := s.cfg.Upstream.ListTasks(r.Context(), api.TaskListOptions{
		Device:   s.cfg.PinnedDevice,
		Page:     1,
		PageSize: 50,
	})
	if err != nil {
		s.writeUpstreamError(w, err)
		return
	}
	for _, t := range resp.Tasks {
		if t.EffectiveID() == taskID {
			s.logf("relay get_task token=%s task=%s status=%s", rec.ID, taskID, t.Status)
			writeRelayOK(w, http.StatusOK, toSafeTask(t))
			return
		}
	}
	writeRelayErr(w, http.StatusNotFound, "task_not_found", fmt.Sprintf("task %q not found", taskID))
}

// handleRemoteMCP serves a strictly scoped Streamable HTTP MCP endpoint for remote assistants
// (e.g., ChatGPT Dots, Claude Duet). Exposes ONLY send_url, send_book, and list_tasks.
func (s *Server) handleRemoteMCP(w http.ResponseWriter, r *http.Request, rec *TokenRecord) {
	// Base64 encoding inflates ~33%, so allow room over MaxUploadBytes.
	r.Body = http.MaxBytesReader(w, r.Body, (s.cfg.MaxUploadBytes*4)/3+(1<<20))
	var rpcReq struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id,omitempty"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&rpcReq); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"jsonrpc": "2.0",
			"error":   map[string]any{"code": -32700, "message": "parse error"},
		})
		return
	}

	reply := func(result any) {
		writeJSON(w, http.StatusOK, map[string]any{
			"jsonrpc": "2.0",
			"id":      rpcReq.ID,
			"result":  result,
		})
	}
	replyErr := func(code int, msg string) {
		writeJSON(w, http.StatusOK, map[string]any{
			"jsonrpc": "2.0",
			"id":      rpcReq.ID,
			"error":   map[string]any{"code": code, "message": msg},
		})
	}

	switch rpcReq.Method {
	case "initialize":
		reply(map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "xteink-relay", "version": version.Version},
		})
	case "notifications/initialized", "initialized":
		w.WriteHeader(http.StatusAccepted)
	case "ping":
		reply(map[string]any{})
	case "tools/list":
		tools := []map[string]any{}
		if rec.HasScope(ScopeSend) {
			tools = append(tools,
				map[string]any{
					"name":        "send_url",
					"description": "Extract a web article and queue it to the owner's pinned XTEINK e-reader.",
					"inputSchema": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"url":     map[string]any{"type": "string", "description": "Public http(s) URL to send."},
							"to":      map[string]any{"type": "string", "description": "Optional destination path on reader."},
							"clean":   map[string]any{"type": "boolean", "description": "Enable reader cleaning (default true)."},
							"summary": map[string]any{"type": "boolean", "description": "Include AI summary (default false)."},
						},
						"required": []string{"url"},
					},
				},
				map[string]any{
					"name":        "send_book",
					"description": "Upload a base64-encoded e-book file (allowlisted extensions only, e.g. .epub) and queue it to the owner's pinned XTEINK e-reader.",
					"inputSchema": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"filename":       map[string]any{"type": "string", "description": "Filename with extension (e.g. essay.epub)."},
							"content_base64": map[string]any{"type": "string", "description": "Base64-encoded file bytes."},
							"to":             map[string]any{"type": "string", "description": "Optional destination folder on reader."},
						},
						"required": []string{"filename", "content_base64"},
					},
				},
			)
		}
		if rec.HasScope(ScopeTasksRead) {
			tools = append(tools, map[string]any{
				"name":        "list_tasks",
				"description": "Check cloud delivery status for tasks queued to the owner's pinned XTEINK e-reader.",
				"inputSchema": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"task_id": map[string]any{"type": "string", "description": "Optional specific task_id to inspect."},
						"status":  map[string]any{"type": "string", "description": "Optional status filter (pending, processing, done, failed)."},
					},
				},
			})
		}
		reply(map[string]any{"tools": tools})
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(rpcReq.Params, &params); err != nil {
			replyErr(-32602, "invalid tools/call params")
			return
		}
		reply(s.callScopedMCPTool(r.Context(), rec, params.Name, params.Arguments))
	default:
		replyErr(-32601, "method not found: "+rpcReq.Method)
	}
}

func (s *Server) callScopedMCPTool(ctx context.Context, rec *TokenRecord, name string, rawArgs json.RawMessage) map[string]any {
	if len(rawArgs) == 0 {
		rawArgs = json.RawMessage(`{}`)
	}
	mcpErr := func(msg string) map[string]any {
		return map[string]any{
			"isError": true,
			"content": []map[string]any{{"type": "text", "text": msg}},
		}
	}
	mcpJSON := func(v any) map[string]any {
		b, _ := json.MarshalIndent(v, "", "  ")
		return map[string]any{
			"content": []map[string]any{{"type": "text", "text": string(b)}},
		}
	}

	switch name {
	case "send_url":
		if !rec.HasScope(ScopeSend) {
			return mcpErr("forbidden: relay token lacks send scope")
		}
		var args struct {
			URL     string `json:"url"`
			To      string `json:"to"`
			Clean   *bool  `json:"clean"`
			Summary bool   `json:"summary"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return mcpErr("invalid arguments")
		}
		if err := ValidatePublicHTTPURL(args.URL); err != nil {
			return mcpErr(err.Error())
		}
		clean := true
		if args.Clean != nil {
			clean = *args.Clean
		}
		res, err := s.cfg.Upstream.PushURL(ctx, s.cfg.PinnedDevice, strings.TrimSpace(args.URL), strings.TrimSpace(args.To), clean, args.Summary)
		if err != nil {
			return mcpErr(safeUpstreamMessage(err))
		}
		return mcpJSON(toSafePushResponse(res))

	case "send_book":
		if !rec.HasScope(ScopeSend) {
			return mcpErr("forbidden: relay token lacks send scope")
		}
		var args struct {
			Filename      string `json:"filename"`
			ContentBase64 string `json:"content_base64"`
			To            string `json:"to"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return mcpErr("invalid arguments")
		}
		filename := api.SanitizeFilename(args.Filename)
		if err := s.checkAllowedExtension(filename); err != nil {
			return mcpErr(err.Error())
		}
		data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(args.ContentBase64))
		if err != nil {
			return mcpErr("invalid base64 content")
		}
		if int64(len(data)) > s.cfg.MaxUploadBytes {
			return mcpErr(fmt.Sprintf("file exceeds maximum size (%d bytes)", s.cfg.MaxUploadBytes))
		}
		res, err := s.cfg.Upstream.PushBytes(ctx, api.PushBytesOptions{
			Device:     s.cfg.PinnedDevice,
			Filename:   filename,
			Data:       data,
			Kind:       "file",
			OverrideTo: strings.TrimSpace(args.To),
		})
		if err != nil {
			return mcpErr(safeUpstreamMessage(err))
		}
		return mcpJSON(toSafePushResponse(res))

	case "list_tasks":
		if !rec.HasScope(ScopeTasksRead) {
			return mcpErr("forbidden: relay token lacks tasks:read scope")
		}
		var args struct {
			TaskID string `json:"task_id"`
			Status string `json:"status"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return mcpErr("invalid arguments")
		}
		resp, err := s.cfg.Upstream.ListTasks(ctx, api.TaskListOptions{
			Device:   s.cfg.PinnedDevice,
			Status:   strings.TrimSpace(args.Status),
			Page:     1,
			PageSize: 30,
		})
		if err != nil {
			return mcpErr(safeUpstreamMessage(err))
		}
		if tid := strings.TrimSpace(args.TaskID); tid != "" {
			for _, t := range resp.Tasks {
				if t.EffectiveID() == tid {
					return mcpJSON(toSafeTask(t))
				}
			}
			return mcpErr(fmt.Sprintf("task %q not found", tid))
		}
		safe := make([]SafeTask, 0, len(resp.Tasks))
		for _, t := range resp.Tasks {
			safe = append(safe, toSafeTask(t))
		}
		return mcpJSON(map[string]any{
			"device_id":   s.cfg.PinnedDevice.CanonicalID(),
			"device_name": s.cfg.PinnedDevice.DisplayName(),
			"total":       resp.Total,
			"tasks":       safe,
		})

	default:
		return mcpErr(fmt.Sprintf("tool %q is not permitted on scoped relay", name))
	}
}

func (s *Server) checkAllowedExtension(filename string) error {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(filename), "."))
	if ext == "" || !s.allowedExt[ext] {
		return fmt.Errorf("file extension .%s is not allowed on this relay", ext)
	}
	return nil
}

func (s *Server) writeUpstreamError(w http.ResponseWriter, err error) {
	if api.IsUnauthorized(err) {
		writeRelayErr(w, http.StatusUnauthorized, "upstream_auth_expired",
			"XT-Cloud session on relay expired; owner must re-authenticate privately on the relay host")
		return
	}
	writeRelayErr(w, http.StatusBadGateway, "upstream_error", safeUpstreamMessage(err))
}

func safeUpstreamMessage(err error) string {
	if api.IsUnauthorized(err) {
		return "XT-Cloud session on relay expired; owner must re-authenticate privately on the relay host"
	}
	var apiErr *api.APIError
	if errors.As(err, &apiErr) {
		return fmt.Sprintf("upstream error (%s): %s", apiErr.Code, apiErr.Message)
	}
	return "upstream XT-Cloud request failed"
}

func (s *Server) logf(format string, args ...any) {
	if s.cfg.LogWriter == nil {
		return
	}
	fmt.Fprintf(s.cfg.LogWriter, "[xteink-relay] "+format+"\n", args...)
}

func toSafePushResponse(res *api.PushResult) SafePushResponse {
	if res == nil {
		return SafePushResponse{}
	}
	return SafePushResponse{
		Kind:       res.Kind,
		DeviceID:   res.DeviceID,
		DeviceName: res.DeviceName,
		Filename:   res.Filename,
		SavePath:   res.SavePath,
		Status:     res.Status,
		TaskID:     res.TaskID,
	}
}

func toSafeTask(t api.Task) SafeTask {
	return SafeTask{
		TaskID:       t.EffectiveID(),
		Status:       t.Status,
		TaskType:     t.TaskType,
		SavePath:     t.SavePath,
		DeviceID:     t.DeviceID,
		ErrorMessage: t.ErrorMessage,
		CreatedAt:    t.CreatedAt,
	}
}

// ValidatePublicHTTPURL checks that rawURL is a valid public http(s) URL and blocks
// localhost / private / link-local / cloud-metadata hosts to reduce SSRF risk.
func ValidatePublicHTTPURL(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	u, err := url.ParseRequestURI(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("url must be a valid http(s) URL")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return errors.New("private or local hostnames are not allowed")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return errors.New("private, loopback, or link-local IP addresses are not allowed")
		}
	}
	return nil
}

func writeRelayOK(w http.ResponseWriter, status int, data any) {
	writeJSON(w, status, map[string]any{"ok": true, "data": data})
}

func writeRelayErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"ok": false,
		"error": map[string]any{
			"code":    code,
			"message": msg,
		},
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type rateLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	hits   map[string][]time.Time
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{
		limit:  limit,
		window: window,
		hits:   map[string][]time.Time{},
	}
}

func (l *rateLimiter) Allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-l.window)
	prev := l.hits[key]
	kept := prev[:0]
	for _, ts := range prev {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= l.limit {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, now)
	return true
}
