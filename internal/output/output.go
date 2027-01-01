package output

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/ewijaya/xteink-cli/internal/i18n"
)

// Semantic exit codes for scripts and AI agents.
const (
	ExitOK        = 0
	ExitError     = 1
	ExitUsage     = 2
	ExitNotFound  = 3
	ExitAuth      = 4
	ExitUpstream  = 5
)

// CLIError wraps an error with a machine-readable code and process exit code.
type CLIError struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	Data     any    `json:"-"`
	ExitCode int    `json:"-"`
	Err      error  `json:"-"`
}

func (e *CLIError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Code
}

func (e *CLIError) Unwrap() error {
	return e.Err
}

// NewError creates a typed CLIError.
func NewError(exitCode int, code, msg string, err error) *CLIError {
	return &CLIError{
		Code:     code,
		Message:  msg,
		ExitCode: exitCode,
		Err:      err,
	}
}

// Envelope is the stable JSON response format when --json is enabled.
type Envelope struct {
	OK    bool       `json:"ok"`
	Data  any        `json:"data,omitempty"`
	Error *ErrorBody `json:"error,omitempty"`
}

// ErrorBody is the structured error inside Envelope.
type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// WriteJSON writes a success JSON envelope to w.
func WriteJSON(w io.Writer, data any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(Envelope{
		OK:   true,
		Data: data,
	})
}

// WriteError formats an error for either JSON mode (stdout) or human mode (stderr),
// and returns the process exit code.
func WriteError(stdout, stderr io.Writer, jsonMode bool, err error) int {
	if err == nil {
		return ExitOK
	}
	code := "error"
	exitCode := ExitError
	msg := err.Error()

	var data any
	var cliErr *CLIError
	if errors.As(err, &cliErr) {
		if cliErr.Code != "" {
			code = cliErr.Code
		}
		if cliErr.ExitCode > 0 {
			exitCode = cliErr.ExitCode
		}
		if cliErr.Message != "" {
			msg = cliErr.Message
		}
		data = cliErr.Data
	}

	if jsonMode {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(Envelope{
			OK:   false,
			Data: data,
			Error: &ErrorBody{
				Code:    code,
				Message: msg,
			},
		})
	} else {
		// Human mode only: translate static messages. JSON stays English.
		if translated, ok := i18n.ErrorMessage(code); ok {
			msg = translated
		}
		fmt.Fprintf(stderr, "%s (%s): %s\n", i18n.T("cli.error_label"), code, msg)
	}
	return exitCode
}

// IsTTY reports whether f is connected to an interactive terminal.
func IsTTY(f *os.File) bool {
	if f == nil {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}
