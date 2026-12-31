package api

import "encoding/json"

// LoginRequest is sent to POST /auth/login.
type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// LoginResponse normalizes access_token / token / jwt from POST /auth/login.
type LoginResponse struct {
	AccessToken  string `json:"access_token,omitempty"`
	Token        string `json:"token,omitempty"`
	JWT          string `json:"jwt,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	User         *User  `json:"user,omitempty"`
	Detail       any    `json:"detail,omitempty"`
	Message      string `json:"message,omitempty"`
	Error        string `json:"error,omitempty"`
}

// EffectiveToken returns whichever token field the server populated.
func (r *LoginResponse) EffectiveToken() string {
	if r == nil {
		return ""
	}
	if r.AccessToken != "" {
		return r.AccessToken
	}
	if r.Token != "" {
		return r.Token
	}
	return r.JWT
}

// User represents GET /api/v1/user/me.
type User struct {
	ID              string  `json:"id"`
	UserNumber      int64   `json:"user_number"`
	Nickname        string  `json:"nickname"`
	Email           string  `json:"email"`
	PhoneNumber     *string `json:"phone_number,omitempty"`
	Username        *string `json:"username,omitempty"`
	Role            string  `json:"role"`
	IsActive        bool    `json:"is_active"`
	CurrentLanguage string  `json:"current_language,omitempty"`
	ReadingPublic   bool    `json:"reading_public"`
	CreatedAt       string  `json:"created_at,omitempty"`
	UpdatedAt       string  `json:"updated_at,omitempty"`
}

// AppUsageRules describes supported import formats for a device.
type AppUsageRules struct {
	AutoConvert       bool     `json:"auto_convert,omitempty"`
	BookImportFormats []string `json:"book_import_formats,omitempty"`
	FontImportFormats []string `json:"font_import_formats,omitempty"`
	Wallpaper         []string `json:"wallpaper,omitempty"`
}

// Device represents an entry from GET /api/v1/device/binding.
type Device struct {
	ID                    string         `json:"id"`
	DeviceID              string         `json:"device_id"`
	DeviceType            string         `json:"device_type"`
	ModelName             string         `json:"model_name"`
	Nickname              *string        `json:"nickname,omitempty"`
	Brand                 string         `json:"brand,omitempty"`
	ColorCode             string         `json:"color_code,omitempty"`
	ColorName             string         `json:"color_name,omitempty"`
	Version               string         `json:"version,omitempty"`
	LatestFirmwareVersion string         `json:"latest_firmware_version,omitempty"`
	ScreenWidth           int            `json:"screen_width,omitempty"`
	ScreenHeight          int            `json:"screen_height,omitempty"`
	Selected              bool           `json:"selected"`
	AppUsageRules         *AppUsageRules `json:"app_usage_rules,omitempty"`
	CreatedAt             string         `json:"created_at,omitempty"`
	UpdatedAt             string         `json:"updated_at,omitempty"`
}

// DisplayName returns the friendliest human-readable name for a device.
func (d Device) DisplayName() string {
	if d.Nickname != nil && *d.Nickname != "" {
		return *d.Nickname
	}
	if d.ModelName != "" {
		return d.ModelName
	}
	if d.DeviceID != "" {
		return d.DeviceID
	}
	return d.ID
}

// CanonicalID returns the hardware device_id preferred by XT-Cloud APIs.
func (d Device) CanonicalID() string {
	if d.DeviceID != "" {
		return d.DeviceID
	}
	return d.ID
}

// DeviceBindingResponse wraps GET /api/v1/device/binding.
type DeviceBindingResponse struct {
	Success bool     `json:"success"`
	Data    []Device `json:"data"`
	Error   string   `json:"error,omitempty"`
	Message string   `json:"message,omitempty"`
}

// UploadSignatureRequest is sent to POST /api/v1/upload/signature.
type UploadSignatureRequest struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	FileMD5     string `json:"file_md5"`
	FileSize    int64  `json:"file_size"`
	Prefix      string `json:"prefix,omitempty"`
}

// UploadSignatureResponse is returned by POST /api/v1/upload/signature.
type UploadSignatureResponse struct {
	Success       bool   `json:"success"`
	InstantUpload bool   `json:"instant_upload"`
	Host          string `json:"host"`
	Key           string `json:"key"`
	Policy        string `json:"policy"`
	AccessKeyID   string `json:"access_key_id"`
	Signature     string `json:"signature"`
	ContentType   string `json:"content_type"`
	DownloadURL   string `json:"download_url"`
	Error         string `json:"error,omitempty"`
	Message       string `json:"message,omitempty"`
}

// UploadCallbackRequest is sent to POST /api/v1/upload/callback.
type UploadCallbackRequest struct {
	OSSKey      string `json:"oss_key"`
	Filename    string `json:"filename"`
	FileSize    int64  `json:"file_size"`
	FileMD5     string `json:"file_md5"`
	ContentType string `json:"content_type"`
}

// UploadCallbackResponse is returned by POST /api/v1/upload/callback.
type UploadCallbackResponse struct {
	Success     bool   `json:"success"`
	DownloadURL string `json:"download_url,omitempty"`
	Error       string `json:"error,omitempty"`
	Message     string `json:"message,omitempty"`
}

// CreateDeviceTaskRequest is sent to POST /api/v1/device/tasks.
type CreateDeviceTaskRequest struct {
	DeviceID string `json:"device_id"`
	FileURL  string `json:"file_url"`
	SavePath string `json:"save_path"`
}

// URLImportRequest is sent to POST /api/v1/ai/url_plain_text_and_submit.
type URLImportRequest struct {
	URL            string `json:"url"`
	DeviceID       string `json:"device_id"`
	DeviceSavePath string `json:"device_save_path"`
	EnableSummary  bool   `json:"enable_summary"`
	EnableClean    bool   `json:"enable_clean"`
}

// Task represents a cloud push/conversion/url task.
type Task struct {
	TaskID        string `json:"task_id,omitempty"`
	ID            string `json:"id,omitempty"`
	DeviceID      string `json:"device_id,omitempty"`
	TaskType      string `json:"task_type,omitempty"`
	Status        string `json:"status,omitempty"`
	SavePath      string `json:"save_path,omitempty"`
	FileURL       string `json:"file_url,omitempty"`
	InputFileURL  string `json:"input_file_url,omitempty"`
	OutputFileURL string `json:"output_file_url,omitempty"`
	FileSize      int64  `json:"file_size,omitempty"`
	ErrorMessage  string `json:"error_message,omitempty"`
	CreatedAt     any    `json:"created_at,omitempty"`
	UpdatedAt     any    `json:"updated_at,omitempty"`
}

// EffectiveID returns task_id if present, otherwise id.
func (t Task) EffectiveID() string {
	if t.TaskID != "" {
		return t.TaskID
	}
	return t.ID
}

// IsTerminal reports whether the task has finished.
func (t Task) IsTerminal() bool {
	switch t.Status {
	case "done", "failed", "cancelled":
		return true
	default:
		return false
	}
}

// TaskListResponse wraps GET /api/v1/device/tasks.
type TaskListResponse struct {
	Success         bool   `json:"success"`
	Tasks           []Task `json:"tasks"`
	Total           int    `json:"total"`
	TotalDone       int    `json:"total_done"`
	TotalPending    int    `json:"total_pending"`
	TotalProcessing int    `json:"total_processing"`
	Error           string `json:"error,omitempty"`
	Message         string `json:"message,omitempty"`
}

// TaskMutationResponse handles varied task creation envelopes ({task:{...}}, {data:{...}}, or flat Task).
type TaskMutationResponse struct {
	Success bool            `json:"success,omitempty"`
	Message string          `json:"message,omitempty"`
	Error   string          `json:"error,omitempty"`
	Task    *Task           `json:"task,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
	// Flat task fields if returned at top level.
	TaskID   string `json:"task_id,omitempty"`
	ID       string `json:"id,omitempty"`
	Status   string `json:"status,omitempty"`
	SavePath string `json:"save_path,omitempty"`
	DeviceID string `json:"device_id,omitempty"`
	TaskType string `json:"task_type,omitempty"`
}

// ExtractTask extracts a Task from any of XT-Cloud's task creation response shapes.
func (r *TaskMutationResponse) ExtractTask() *Task {
	if r == nil {
		return nil
	}
	if r.Task != nil && r.Task.EffectiveID() != "" {
		return r.Task
	}
	if len(r.Data) > 0 && string(r.Data) != "null" {
		var nested struct {
			Task *Task `json:"task"`
		}
		if err := json.Unmarshal(r.Data, &nested); err == nil && nested.Task != nil && nested.Task.EffectiveID() != "" {
			return nested.Task
		}
		var t Task
		if err := json.Unmarshal(r.Data, &t); err == nil && (t.EffectiveID() != "" || t.Status != "") {
			return &t
		}
	}
	if r.TaskID != "" || r.ID != "" || r.Status != "" {
		return &Task{
			TaskID:   r.TaskID,
			ID:       r.ID,
			Status:   r.Status,
			SavePath: r.SavePath,
			DeviceID: r.DeviceID,
			TaskType: r.TaskType,
		}
	}
	return nil
}

// PushResult summarizes a send operation (file, text, or URL).
type PushResult struct {
	Kind          string `json:"kind"` // "file", "text", "url"
	DeviceID      string `json:"device_id"`
	DeviceName    string `json:"device_name,omitempty"`
	Filename      string `json:"filename,omitempty"`
	SavePath      string `json:"save_path"`
	FileSize      int64  `json:"file_size,omitempty"`
	FileMD5       string `json:"file_md5,omitempty"`
	InstantUpload bool   `json:"instant_upload,omitempty"`
	DryRun        bool   `json:"dry_run,omitempty"`
	Status        string `json:"status"` // "queued", "done", "dry_run", etc.
	TaskID        string `json:"task_id,omitempty"`
	DownloadURL   string `json:"download_url,omitempty"`
	Task          *Task  `json:"task,omitempty"`
}
