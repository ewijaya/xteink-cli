package output

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ewijaya/xteink-cli/internal/i18n"
)

func TestWriteErrorTranslatesHumanModeOnly(t *testing.T) {
	i18n.Set(i18n.ZH)
	defer i18n.Set(i18n.EN)
	err := NewError(ExitAuth, "not_authenticated", "not logged in; run `xteink login`", nil)

	var stdout, stderr bytes.Buffer
	if code := WriteError(&stdout, &stderr, false, err); code != ExitAuth {
		t.Fatalf("exit code = %d", code)
	}
	if got := stderr.String(); !strings.HasPrefix(got, "错误 (not_authenticated): 未登录") {
		t.Fatalf("human output not translated: %q", got)
	}

	stdout.Reset()
	WriteError(&stdout, &stderr, true, err)
	var env Envelope
	if uErr := json.Unmarshal(stdout.Bytes(), &env); uErr != nil {
		t.Fatal(uErr)
	}
	if env.Error.Message != "not logged in; run `xteink login`" {
		t.Fatalf("JSON message must stay English, got %q", env.Error.Message)
	}
}
