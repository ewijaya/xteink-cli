package i18n

import (
	"regexp"
	"strings"
	"testing"
)

var verbRe = regexp.MustCompile(`%[-+# 0-9.]*[a-zA-Z%]`)

func TestCatalogsMatchEnglish(t *testing.T) {
	for key, zh := range catalogs[ZH] {
		if strings.HasPrefix(key, "error.") {
			continue
		}
		en, ok := catalogs[EN][key]
		if !ok {
			t.Errorf("zh key %q has no English fallback", key)
			continue
		}
		if a, b := verbRe.FindAllString(en, -1), verbRe.FindAllString(zh, -1); strings.Join(a, ",") != strings.Join(b, ",") {
			t.Errorf("key %q: format verbs differ: en=%v zh=%v", key, a, b)
		}
	}
	for key := range catalogs[EN] {
		if _, ok := catalogs[ZH][key]; !ok {
			t.Errorf("English key %q is missing a Chinese translation", key)
		}
	}
}

func TestDetectPrecedence(t *testing.T) {
	cases := []struct {
		xteink, lcAll, lcMessages, lang string
		want                            Lang
	}{
		{"", "", "", "", EN},
		{"", "", "", "zh_CN.UTF-8", ZH},
		{"", "", "", "en_US.UTF-8", EN},
		{"", "C", "", "zh_CN.UTF-8", EN},
		{"", "", "zh_TW.UTF-8", "en_US.UTF-8", ZH},
		{"en", "zh_CN.UTF-8", "", "", EN},
		{"zh-CN", "", "", "en_US.UTF-8", ZH},
	}
	for _, c := range cases {
		t.Setenv("XTEINK_LANG", c.xteink)
		t.Setenv("LC_ALL", c.lcAll)
		t.Setenv("LC_MESSAGES", c.lcMessages)
		t.Setenv("LANG", c.lang)
		if got := Detect(); got != c.want {
			t.Errorf("Detect(%+v) = %q, want %q", c, got, c.want)
		}
	}
}

func TestTAndErrorMessage(t *testing.T) {
	defer Set(EN)

	Set(EN)
	if got := T("tui.loaded", 3, 1, 2); got != "Loaded 3 books, 1 tasks, 2 device(s)" {
		t.Fatalf("en T = %q", got)
	}
	if _, ok := ErrorMessage("not_authenticated"); ok {
		t.Fatal("English should keep the original error message")
	}

	Set(ZH)
	if got := T("tui.tab_books"); got != "1 书库" {
		t.Fatalf("zh T = %q", got)
	}
	if got := T("no.such.key"); got != "no.such.key" {
		t.Fatalf("missing key should echo itself, got %q", got)
	}
	if msg, ok := ErrorMessage("not_authenticated"); !ok || !strings.Contains(msg, "xteink login") {
		t.Fatalf("zh error message = %q, %v", msg, ok)
	}
	if _, ok := ErrorMessage("partial_failure"); ok {
		t.Fatal("dynamic messages should not be translated")
	}
}
