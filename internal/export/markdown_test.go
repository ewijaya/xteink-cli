package export

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ewijaya/xteink-cli/internal/api"
)

func TestMarkdownAndSplitExport(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 30, 0, 0, time.UTC)
	books := []api.ReadingBook{
		{
			BookName:        "Count of Monte Cristo_20261107_1034_XT.epub",
			ProgressPercent: 96,
			DurationSeconds: 61380,
			LastReadAt:      "2026-12-30T10:00:00Z",
		},
		{
			BookName:        "Finished Book.epub",
			ProgressPercent: 100,
			DurationSeconds: 3600,
			IsFinished:      true,
		},
	}
	bms := map[string][]api.Bookmark{
		books[0].BookName: {
			{ID: "1", ChapterTitle: "Chapter 1", Content: "Wait and hope.", CreatedAt: "2026-11-15T09:31:29Z"},
		},
	}

	lib := BuildLibraryExport("foolishbrat", books, bms, now)
	if lib.TotalBooks != 2 || lib.FinishedBooks != 1 || lib.ReadingBooks != 1 || lib.TotalBookmarks != 1 {
		t.Fatalf("unexpected totals: %+v", lib)
	}

	md := RenderMarkdown(lib)
	for _, want := range []string{
		"# XTEINK Reading Library & Bookmarks",
		"Count of Monte Cristo",
		"17h 03m",
		"> Wait and hope.",
		"total_bookmarks: 1",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("rendered markdown missing %q:\n%s", want, md)
		}
	}

	outDir := t.TempDir()
	written, err := WriteSplitMarkdown(lib, outDir)
	if err != nil {
		t.Fatalf("WriteSplitMarkdown failed: %v", err)
	}
	if len(written) != 3 { // INDEX.md + 2 book files
		t.Fatalf("expected 3 files, got %v", written)
	}
	bookFile := filepath.Join(outDir, "count-of-monte-cristo.md")
	data, err := os.ReadFile(bookFile)
	if err != nil {
		t.Fatalf("read split file: %v", err)
	}
	if !strings.Contains(string(data), "progress_percent: 96") || !strings.Contains(string(data), "> Wait and hope.") {
		t.Fatalf("unexpected split file content:\n%s", string(data))
	}
}
