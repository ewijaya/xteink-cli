package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ewijaya/xteink-cli/internal/version"
)

// APIError represents an upstream HTTP or XT-Cloud business error.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
	Body       string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.StatusCode > 0 {
		return fmt.Sprintf("HTTP %d", e.StatusCode)
	}
	return "api error"
}

// IsUnauthorized reports whether the error is an HTTP 401 or 403 auth failure.
func IsUnauthorized(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode == http.StatusUnauthorized
	}
	return false
}

// Client talks to the XTEINK XT-Cloud REST API.
type Client struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client
	// UploadHTTPClient sends file bytes to OSS. It has no overall timeout, so large
	// files on slow links are bounded by the caller's context instead of a fixed 60s.
	// Nil falls back to HTTPClient.
	UploadHTTPClient *http.Client
	Verbose          bool
	LogWriter        io.Writer
	UserAgent        string
}

// NewClient constructs a Client for baseURL and optional bearer token.
func NewClient(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   strings.TrimSpace(token),
		HTTPClient: &http.Client{
			Timeout: 60 * time.Second,
		},
		UploadHTTPClient: newUploadHTTPClient(),
		UserAgent:        "xteink-cli/" + version.Version + " (+https://github.com/ewijaya/xteink-cli)",
	}
}

func newUploadHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	// Once the body is fully written, OSS should answer promptly.
	tr.ResponseHeaderTimeout = 60 * time.Second
	return &http.Client{Transport: tr}
}

type requestOptions struct {
	skipAuth         bool
	skipDeviceHeader bool
	device           *Device
	query            url.Values
	maxRetries       int
}

// Login authenticates with email/phone + password via POST /auth/login.
func (c *Client) Login(ctx context.Context, username, password string) (*LoginResponse, error) {
	var resp LoginResponse
	err := c.doJSON(ctx, http.MethodPost, "/auth/login", LoginRequest{
		Username: username,
		Password: password,
	}, &resp, requestOptions{
		skipAuth:         true,
		skipDeviceHeader: true,
	})
	if err != nil {
		return nil, err
	}
	if resp.EffectiveToken() == "" {
		msg := firstNonEmpty(resp.Error, resp.Message, extractDetail(resp.Detail), "login succeeded without access token")
		return nil, &APIError{StatusCode: http.StatusUnauthorized, Code: "auth_failed", Message: msg}
	}
	return &resp, nil
}

// Logout invalidates the current session on the server via POST /auth/logout.
func (c *Client) Logout(ctx context.Context) error {
	return c.doJSON(ctx, http.MethodPost, "/auth/logout", map[string]any{}, nil, requestOptions{
		skipDeviceHeader: true,
	})
}

// GetMe fetches the current authenticated user profile from GET /api/v1/user/me.
func (c *Client) GetMe(ctx context.Context) (*User, error) {
	var u User
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/user/me", nil, &u, requestOptions{
		skipDeviceHeader: true,
		maxRetries:       2,
	}); err != nil {
		return nil, err
	}
	return &u, nil
}

// ListDevices fetches bound XTEINK devices from GET /api/v1/device/binding.
func (c *Client) ListDevices(ctx context.Context) ([]Device, error) {
	var resp DeviceBindingResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/device/binding", nil, &resp, requestOptions{
		skipDeviceHeader: true,
		maxRetries:       2,
	}); err != nil {
		return nil, err
	}
	if !resp.Success && len(resp.Data) == 0 && (resp.Error != "" || resp.Message != "") {
		return nil, &APIError{
			StatusCode: http.StatusBadGateway,
			Code:       "device_list_failed",
			Message:    firstNonEmpty(resp.Error, resp.Message),
		}
	}
	return resp.Data, nil
}

// CheckDeviceModels probes the public GET /api/v1/device/device-models endpoint (useful for doctor).
func (c *Client) CheckDeviceModels(ctx context.Context) error {
	var raw json.RawMessage
	return c.doJSON(ctx, http.MethodGet, "/api/v1/device/device-models", nil, &raw, requestOptions{
		skipAuth:         true,
		skipDeviceHeader: true,
		maxRetries:       1,
	})
}

// TaskListOptions controls filtering for ListTasks.
type TaskListOptions struct {
	Device   *Device
	Status   string
	TaskType string
	Page     int
	PageSize int
}

// ListTasks retrieves queued/completed tasks from GET /api/v1/device/tasks.
func (c *Client) ListTasks(ctx context.Context, opts TaskListOptions) (*TaskListResponse, error) {
	q := url.Values{}
	if opts.Device != nil && opts.Device.CanonicalID() != "" {
		q.Set("device_id", opts.Device.CanonicalID())
	}
	if opts.Status != "" {
		q.Set("status", opts.Status)
	}
	if opts.TaskType != "" {
		q.Set("task_type", opts.TaskType)
	}
	if opts.Page > 0 {
		q.Set("page", strconv.Itoa(opts.Page))
	}
	if opts.PageSize > 0 {
		q.Set("page_size", strconv.Itoa(opts.PageSize))
	}

	var resp TaskListResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/device/tasks", nil, &resp, requestOptions{
		device:     opts.Device,
		query:      q,
		maxRetries: 2,
	}); err != nil {
		return nil, err
	}
	return &resp, nil
}

// DeleteTask cancels/deletes a task via DELETE /api/v1/device/tasks/{taskID}.
func (c *Client) DeleteTask(ctx context.Context, taskID string, device *Device) error {
	path := "/api/v1/device/tasks/" + url.PathEscape(taskID)
	return c.doJSON(ctx, http.MethodDelete, path, nil, nil, requestOptions{
		device: device,
	})
}

// CreateDeviceTask queues a file download task on a device via POST /api/v1/device/tasks.
func (c *Client) CreateDeviceTask(ctx context.Context, device *Device, fileURL, savePath string) (*Task, error) {
	req := CreateDeviceTaskRequest{
		DeviceID: device.CanonicalID(),
		FileURL:  fileURL,
		SavePath: savePath,
	}
	var resp TaskMutationResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/device/tasks", req, &resp, requestOptions{
		device: device,
	}); err != nil {
		return nil, err
	}
	if resp.Error != "" {
		return nil, &APIError{
			StatusCode: http.StatusBadRequest,
			Code:       "task_create_failed",
			Message:    resp.Error,
		}
	}
	task := resp.ExtractTask()
	if task == nil {
		task = &Task{
			DeviceID: device.CanonicalID(),
			Status:   "pending",
			SavePath: savePath,
			FileURL:  fileURL,
		}
	}
	return task, nil
}

// PushURL extracts and queues a web page via POST /api/v1/ai/url_plain_text_and_submit.
func (c *Client) PushURL(ctx context.Context, device *Device, targetURL, savePath string, clean, summary bool) (*PushResult, error) {
	if strings.TrimSpace(savePath) == "" {
		savePath = "/Pushed Books/Web_" + time.Now().Format("2006-01-02")
	}
	req := URLImportRequest{
		URL:            targetURL,
		DeviceID:       device.CanonicalID(),
		DeviceSavePath: savePath,
		EnableSummary:  summary,
		EnableClean:    clean,
	}
	var resp TaskMutationResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/ai/url_plain_text_and_submit", req, &resp, requestOptions{
		device: device,
	}); err != nil {
		return nil, err
	}
	if resp.Error != "" {
		return nil, &APIError{
			StatusCode: http.StatusBadRequest,
			Code:       "url_import_failed",
			Message:    resp.Error,
		}
	}
	task := resp.ExtractTask()
	status := "queued"
	taskID := ""
	actualSavePath := savePath
	if task != nil {
		if task.EffectiveID() != "" {
			taskID = task.EffectiveID()
		}
		if task.Status != "" {
			status = task.Status
		}
		if task.SavePath != "" {
			actualSavePath = task.SavePath
		}
	}
	return &PushResult{
		Kind:       "url",
		DeviceID:   device.CanonicalID(),
		DeviceName: device.DisplayName(),
		SavePath:   actualSavePath,
		Status:     status,
		TaskID:     taskID,
		Task:       task,
	}, nil
}

// UploadSignature requests an Aliyun OSS upload policy via POST /api/v1/upload/signature.
func (c *Client) UploadSignature(ctx context.Context, device *Device, req UploadSignatureRequest) (*UploadSignatureResponse, error) {
	req.Prefix = strings.Trim(req.Prefix, "/")
	var resp UploadSignatureResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/upload/signature", req, &resp, requestOptions{
		device: device,
	}); err != nil {
		return nil, err
	}
	if !resp.Success {
		return nil, &APIError{
			StatusCode: http.StatusBadRequest,
			Code:       "sign_failed",
			Message:    firstNonEmpty(resp.Error, resp.Message, "upload signature request failed"),
		}
	}
	return &resp, nil
}

// UploadCallback notifies XT-Cloud after OSS upload completes via POST /api/v1/upload/callback.
func (c *Client) UploadCallback(ctx context.Context, device *Device, req UploadCallbackRequest) (*UploadCallbackResponse, error) {
	var resp UploadCallbackResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/upload/callback", req, &resp, requestOptions{
		device: device,
	}); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) doJSON(ctx context.Context, method, endpoint string, body any, out any, opts requestOptions) error {
	fullURL := c.BaseURL + endpoint
	if len(opts.query) > 0 {
		fullURL += "?" + opts.query.Encode()
	}

	var payload []byte
	var err error
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request %s %s: %w", method, endpoint, err)
		}
	}

	attempts := 1
	if opts.maxRetries > 0 && method == http.MethodGet {
		attempts += opts.maxRetries
	}

	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(attempt) * 400 * time.Millisecond
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff):
			}
		}

		var bodyReader io.Reader
		if payload != nil {
			bodyReader = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
		if err != nil {
			return fmt.Errorf("build request: %w", err)
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Request-Source", "web")
		req.Header.Set("User-Agent", c.UserAgent)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if !opts.skipAuth && c.Token != "" {
			req.Header.Set("Authorization", "Bearer "+c.Token)
		}
		if !opts.skipDeviceHeader && opts.device != nil {
			if id := opts.device.CanonicalID(); id != "" {
				req.Header.Set("Device-Id", id)
			}
			if dt := strings.TrimSpace(opts.device.DeviceType); dt != "" {
				req.Header.Set("Device-Type", dt)
			}
		}

		c.logf("--> %s %s (auth=%v device=%s)", method, fullURL, !opts.skipAuth && c.Token != "", req.Header.Get("Device-Id"))

		resp, err := c.HTTPClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		respBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}

		c.logf("<-- %d %s (%d bytes)", resp.StatusCode, endpoint, len(respBytes))

		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			lastErr = parseAPIError(resp.StatusCode, respBytes)
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return parseAPIError(resp.StatusCode, respBytes)
		}
		if out != nil && len(bytes.TrimSpace(respBytes)) > 0 {
			if err := json.Unmarshal(respBytes, out); err != nil {
				return &APIError{
					StatusCode: resp.StatusCode,
					Code:       "decode_error",
					Message:    fmt.Sprintf("decode %s %s response: %v", method, endpoint, err),
					Body:       truncate(string(respBytes), 400),
				}
			}
		}
		return nil
	}
	return lastErr
}

func (c *Client) logf(format string, args ...any) {
	if !c.Verbose || c.LogWriter == nil {
		return
	}
	msg := fmt.Sprintf(format, args...)
	if c.Token != "" {
		msg = strings.ReplaceAll(msg, c.Token, "<redacted>")
	}
	fmt.Fprintln(c.LogWriter, "[xteink]", msg)
}

func parseAPIError(status int, body []byte) *APIError {
	var parsed struct {
		Error   string `json:"error"`
		Message string `json:"message"`
		Detail  any    `json:"detail"`
	}
	_ = json.Unmarshal(body, &parsed)
	msg := firstNonEmpty(parsed.Error, parsed.Message, extractDetail(parsed.Detail))
	if msg == "" {
		msg = strings.TrimSpace(truncate(string(body), 240))
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	code := "upstream_error"
	switch status {
	case http.StatusUnauthorized:
		code = "auth_expired"
	case http.StatusForbidden:
		code = "forbidden"
	case http.StatusNotFound:
		code = "not_found"
	case http.StatusTooManyRequests:
		code = "rate_limited"
	}
	return &APIError{
		StatusCode: status,
		Code:       code,
		Message:    msg,
		Body:       truncate(string(body), 400),
	}
}

func extractDetail(v any) string {
	switch d := v.(type) {
	case string:
		return d
	case map[string]any:
		if s, ok := d["message"].(string); ok {
			return s
		}
		if s, ok := d["msg"].(string); ok {
			return s
		}
	case []any:
		var parts []string
		for _, item := range d {
			if m, ok := item.(map[string]any); ok {
				if msg, ok := m["msg"].(string); ok {
					parts = append(parts, msg)
				}
			}
		}
		return strings.Join(parts, "; ")
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
