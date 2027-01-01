// Package i18n localizes human-readable CLI and TUI text. JSON output, error
// codes, and flags are never translated, so scripts and agents see the same
// output in every locale.
package i18n

import (
	"fmt"
	"os"
	"strings"
	"sync"
)

// Lang is a supported UI language.
type Lang string

const (
	EN Lang = "en"
	ZH Lang = "zh" // Simplified Chinese
)

var (
	mu      sync.RWMutex
	current Lang
	once    sync.Once
)

// Detect picks the UI language: XTEINK_LANG first, then the POSIX locale
// variables LC_ALL, LC_MESSAGES and LANG (the first one that is set wins).
// Any zh* value selects Chinese; everything else is English.
func Detect() Lang {
	for _, name := range []string{"XTEINK_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return parse(v)
		}
	}
	return EN
}

func parse(v string) Lang {
	if strings.HasPrefix(strings.ToLower(v), "zh") {
		return ZH
	}
	return EN
}

// Current returns the active language, detecting it on first use.
func Current() Lang {
	once.Do(func() {
		mu.Lock()
		if current == "" {
			current = Detect()
		}
		mu.Unlock()
	})
	mu.RLock()
	defer mu.RUnlock()
	return current
}

// Set overrides the active language (used by tests).
func Set(l Lang) {
	once.Do(func() {})
	mu.Lock()
	current = l
	mu.Unlock()
}

// T returns the message for key in the active language, falling back to
// English, and formats it with args when given.
func T(key string, args ...any) string {
	msg, ok := catalogs[Current()][key]
	if !ok {
		if msg, ok = catalogs[EN][key]; !ok {
			msg = key
		}
	}
	if len(args) > 0 {
		return fmt.Sprintf(msg, args...)
	}
	return msg
}

// ErrorMessage returns a translated message for an error code in the active
// language. It reports false for English or untranslated codes, so callers
// keep the original (often more detailed) English message.
func ErrorMessage(code string) (string, bool) {
	if Current() == EN {
		return "", false
	}
	msg, ok := catalogs[Current()]["error."+code]
	return msg, ok
}
