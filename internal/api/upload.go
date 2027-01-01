package api

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"strings"
)

// PushBytesOptions configures uploading raw bytes (from a file or pasted text) to a device.
type PushBytesOptions struct {
	Device      *Device
	Filename    string
	Data        []byte
	Kind        string // "file" or "text"
	OverrideTo  string
	DryRun      bool
	ContentType string // optional override
	Prefix      string // optional override
}

// PushFile reads localPath and pushes it to the target device via OSS + device/tasks.
func (c *Client) PushFile(ctx context.Context, device *Device, localPath, overrideTo string, dryRun bool) (*PushResult, error) {
	data, err := os.ReadFile(localPath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", localPath, err)
	}
	return c.PushBytes(ctx, PushBytesOptions{
		Device:     device,
		Filename:   localPath,
		Data:       data,
		Kind:       "file",
		OverrideTo: overrideTo,
		DryRun:     dryRun,
	})
}

// PushBytes runs the 4-stage XT-Cloud push flow:
// 1. POST /api/v1/upload/signature (hex MD5, size, prefix)
// 2. Multipart POST to Aliyun OSS (skipped when instant_upload is true)
// 3. POST /api/v1/upload/callback
// 4. POST /api/v1/device/tasks
func (c *Client) PushBytes(ctx context.Context, opts PushBytesOptions) (*PushResult, error) {
	if opts.Device == nil {
		return nil, &APIError{Code: "missing_device", Message: "target device is required"}
	}
	cleanName := SanitizeFilename(opts.Filename)
	route := RouteForFilename(cleanName)
	if opts.ContentType != "" {
		route.ContentType = opts.ContentType
	}
	if opts.Prefix != "" {
		route.Prefix = opts.Prefix
	}
	savePath := ResolveSavePath(cleanName, route, opts.OverrideTo)
	kind := opts.Kind
	if kind == "" {
		kind = "file"
	}

	sum := md5.Sum(opts.Data)
	fileMD5 := hex.EncodeToString(sum[:])
	fileSize := int64(len(opts.Data))

	if opts.DryRun {
		return &PushResult{
			Kind:       kind,
			DeviceID:   opts.Device.CanonicalID(),
			DeviceName: opts.Device.DisplayName(),
			Filename:   cleanName,
			SavePath:   savePath,
			FileSize:   fileSize,
			FileMD5:    fileMD5,
			DryRun:     true,
			Status:     "dry_run",
		}, nil
	}

	// Stage 1: Request OSS upload signature.
	sig, err := c.UploadSignature(ctx, opts.Device, UploadSignatureRequest{
		Filename:    cleanName,
		ContentType: route.ContentType,
		FileMD5:     fileMD5,
		FileSize:    fileSize,
		Prefix:      route.Prefix,
	})
	if err != nil {
		return nil, wrapStageError("sign_failed", err)
	}

	downloadURL := sig.DownloadURL
	if !sig.InstantUpload {
		// Stage 2: Multipart POST directly to Aliyun OSS.
		if err := c.uploadToOSS(ctx, sig, cleanName, opts.Data); err != nil {
			return nil, wrapStageError("upload_failed", err)
		}

		// Stage 3: Register upload callback (best-effort like web frontend, preserving downloadURL).
		cbContentType := sig.ContentType
		if cbContentType == "" {
			cbContentType = route.ContentType
		}
		cbResp, cbErr := c.UploadCallback(ctx, opts.Device, UploadCallbackRequest{
			OSSKey:      sig.Key,
			Filename:    cleanName,
			FileSize:    fileSize,
			FileMD5:     fileMD5,
			ContentType: cbContentType,
		})
		if cbErr != nil {
			c.logf("warning: upload callback failed (continuing with signature download_url): %v", cbErr)
		} else if cbResp != nil && cbResp.DownloadURL != "" {
			downloadURL = cbResp.DownloadURL
		}
	}

	if strings.TrimSpace(downloadURL) == "" {
		return nil, &APIError{
			Code:    "callback_failed",
			Message: "upload succeeded but server returned no download_url",
		}
	}

	// Stage 4: Enqueue device download task.
	task, err := c.CreateDeviceTask(ctx, opts.Device, downloadURL, savePath)
	if err != nil {
		return nil, wrapStageError("task_create_failed", err)
	}

	status := "queued"
	taskID := ""
	if task != nil {
		taskID = task.EffectiveID()
		if task.Status != "" {
			status = task.Status
		}
	}

	return &PushResult{
		Kind:          kind,
		DeviceID:      opts.Device.CanonicalID(),
		DeviceName:    opts.Device.DisplayName(),
		Filename:      cleanName,
		SavePath:      savePath,
		FileSize:      fileSize,
		FileMD5:       fileMD5,
		InstantUpload: sig.InstantUpload,
		Status:        status,
		TaskID:        taskID,
		DownloadURL:   downloadURL,
		Task:          task,
	}, nil
}

func (c *Client) uploadToOSS(ctx context.Context, sig *UploadSignatureResponse, filename string, data []byte) error {
	if strings.TrimSpace(sig.Host) == "" {
		return &APIError{Code: "upload_failed", Message: "upload signature missing OSS host"}
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	// Field order matters for Aliyun OSS signed POST policies; "file" MUST be last.
	fields := [][2]string{
		{"key", sig.Key},
		{"policy", sig.Policy},
		{"OSSAccessKeyId", sig.AccessKeyID},
		{"signature", sig.Signature},
		{"Content-Type", sig.ContentType},
	}
	for _, kv := range fields {
		if err := mw.WriteField(kv[0], kv[1]); err != nil {
			return fmt.Errorf("write multipart field %s: %w", kv[0], err)
		}
	}

	partHeader := make(textproto.MIMEHeader)
	escapedName := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(filename)
	partHeader.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, escapedName))
	if sig.ContentType != "" {
		partHeader.Set("Content-Type", sig.ContentType)
	} else {
		partHeader.Set("Content-Type", "application/octet-stream")
	}
	fw, err := mw.CreatePart(partHeader)
	if err != nil {
		return fmt.Errorf("create multipart file part: %w", err)
	}
	if _, err := fw.Write(data); err != nil {
		return fmt.Errorf("write multipart file bytes: %w", err)
	}
	if err := mw.Close(); err != nil {
		return fmt.Errorf("close multipart writer: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sig.Host, &body)
	if err != nil {
		return fmt.Errorf("build OSS request: %w", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("User-Agent", c.UserAgent)

	c.logf("--> POST %s (OSS multipart %d bytes)", sig.Host, body.Len())
	httpClient := c.UploadHTTPClient
	if httpClient == nil {
		httpClient = c.HTTPClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return &APIError{Code: "upload_failed", Message: fmt.Sprintf("OSS upload network error: %v", err)}
	}
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()

	respText := string(respBytes)
	c.logf("<-- %d OSS (%d bytes)", resp.StatusCode, len(respBytes))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 || strings.Contains(strings.ToLower(respText), "<error>") {
		return &APIError{
			StatusCode: resp.StatusCode,
			Code:       "upload_failed",
			Message:    fmt.Sprintf("OSS upload failed (HTTP %d): %s", resp.StatusCode, truncate(strings.TrimSpace(respText), 240)),
			Body:       truncate(respText, 400),
		}
	}
	return nil
}

func wrapStageError(stageCode string, err error) error {
	if err == nil {
		return nil
	}
	if apiErr, ok := err.(*APIError); ok {
		if apiErr.Code == "" || apiErr.Code == "upstream_error" {
			cp := *apiErr
			cp.Code = stageCode
			return &cp
		}
		return apiErr
	}
	return &APIError{Code: stageCode, Message: err.Error()}
}
