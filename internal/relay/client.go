package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ewijaya/xteink-cli/internal/api"
	"github.com/ewijaya/xteink-cli/internal/version"
)

// Client calls a scoped xteink relay (Go VPS relay or Cloudflare Worker) using only
// a scoped relay bearer token and optional Cloudflare Access service token headers.
type Client struct {
	BaseURL           string
	Token             string
	CFAccessClientID  string
	CFAccessClientSec string
	HTTPClient        *http.Client
	Verbose           bool
	LogWriter         io.Writer
}

// NewClient constructs a Client for relayBaseURL.
func NewClient(relayBaseURL, relayToken string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(relayBaseURL), "/"),
		Token:   strings.TrimSpace(relayToken),
		HTTPClient: &http.Client{
			Timeout: 60 * time.Second,
		},
	}
}

type relayEnvelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// SendFile uploads a local file via POST /v1/send/file on the scoped relay.
func (c *Client) SendFile(ctx context.Context, localPath, saveTo string) (*SafePushResponse, error) {
	data, err := os.ReadFile(localPath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", localPath, err)
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if strings.TrimSpace(saveTo) != "" {
		if err := mw.WriteField("to", strings.TrimSpace(saveTo)); err != nil {
			return nil, err
		}
	}
	fw, err := mw.CreateFormFile("file", filepath.Base(localPath))
	if err != nil {
		return nil, err
	}
	if _, err := fw.Write(data); err != nil {
		return nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/send/file", &body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	var out SafePushResponse
	if err := c.do(req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SendURL submits a web article URL via POST /v1/send/url on the scoped relay.
func (c *Client) SendURL(ctx context.Context, targetURL, saveTo string, clean, summary bool) (*SafePushResponse, error) {
	payload, err := json.Marshal(map[string]any{
		"url":     targetURL,
		"to":      saveTo,
		"clean":   clean,
		"summary": summary,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/send/url", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	var out SafePushResponse
	if err := c.do(req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// TaskListResult holds scoped relay task list data.
type TaskListResult struct {
	DeviceID        string     `json:"device_id"`
	DeviceName      string     `json:"device_name,omitempty"`
	Total           int        `json:"total"`
	TotalPending    int        `json:"total_pending"`
	TotalProcessing int        `json:"total_processing"`
	TotalDone       int        `json:"total_done"`
	Tasks           []SafeTask `json:"tasks"`
}

// ListTasks retrieves delivery status via GET /v1/tasks on the scoped relay.
func (c *Client) ListTasks(ctx context.Context, status, taskType string) (*TaskListResult, error) {
	q := url.Values{}
	if status != "" {
		q.Set("status", status)
	}
	if taskType != "" {
		q.Set("task_type", taskType)
	}
	u := c.BaseURL + "/v1/tasks"
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	var out TaskListResult
	if err := c.do(req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetTask retrieves a single task's status via GET /v1/tasks/{task_id}.
func (c *Client) GetTask(ctx context.Context, taskID string) (*SafeTask, error) {
	u := c.BaseURL + "/v1/tasks/" + url.PathEscape(taskID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	var out SafeTask
	if err := c.do(req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) do(req *http.Request, out any) error {
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "xteink-cli/"+version.Version)
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if c.CFAccessClientID != "" && c.CFAccessClientSec != "" {
		req.Header.Set("CF-Access-Client-Id", c.CFAccessClientID)
		req.Header.Set("CF-Access-Client-Secret", c.CFAccessClientSec)
	}

	c.logf("--> %s %s (relay_auth=%v cf_access=%v)", req.Method, req.URL.String(), c.Token != "", c.CFAccessClientID != "")

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return &api.APIError{Code: "relay_network_error", Message: err.Error()}
	}
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	_ = resp.Body.Close()
	if readErr != nil {
		return &api.APIError{Code: "relay_read_error", Message: readErr.Error()}
	}
	c.logf("<-- %d %s (%d bytes)", resp.StatusCode, req.URL.Path, len(raw))

	var env relayEnvelope
	if uErr := json.Unmarshal(raw, &env); uErr != nil {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return &api.APIError{StatusCode: resp.StatusCode, Code: "relay_error", Message: fmt.Sprintf("relay HTTP %d", resp.StatusCode)}
		}
		return &api.APIError{StatusCode: resp.StatusCode, Code: "decode_error", Message: "invalid JSON from relay"}
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !env.OK {
		code := "relay_error"
		msg := fmt.Sprintf("relay HTTP %d", resp.StatusCode)
		if env.Error != nil {
			if env.Error.Code != "" {
				code = env.Error.Code
			}
			if env.Error.Message != "" {
				msg = env.Error.Message
			}
		}
		return &api.APIError{
			StatusCode: resp.StatusCode,
			Code:       code,
			Message:    msg,
		}
	}

	if out != nil && len(env.Data) > 0 {
		if err := json.Unmarshal(env.Data, out); err != nil {
			return &api.APIError{StatusCode: resp.StatusCode, Code: "decode_error", Message: "decode relay data: " + err.Error()}
		}
	}
	return nil
}

func (c *Client) logf(format string, args ...any) {
	if !c.Verbose || c.LogWriter == nil {
		return
	}
	msg := fmt.Sprintf(format, args...)
	for _, secret := range []string{c.Token, c.CFAccessClientSec} {
		if secret != "" {
			msg = strings.ReplaceAll(msg, secret, "<redacted>")
		}
	}
	fmt.Fprintln(c.LogWriter, "[xteink-relay-client]", msg)
}
