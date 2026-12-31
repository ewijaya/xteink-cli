package export

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ewijaya/xteink-cli/internal/api"
)

// BookExport combines a book's reading progress metadata with its bookmarks/highlights.
type BookExport struct {
	Book      api.ReadingBook `json:"book"`
	Bookmarks []api.Bookmark  `json:"bookmarks"`
}

// LibraryExport is the top-level structured export payload for JSON and Markdown generation.
type LibraryExport struct {
	ExportedAt     string       `json:"exported_at"`
	Account        string       `json:"account,omitempty"`
	TotalBooks     int          `json:"total_books"`
	FinishedBooks  int          `json:"finished_books"`
	ReadingBooks   int          `json:"reading_books"`
	TotalBookmarks int          `json:"total_bookmarks"`
	TotalSeconds   int64        `json:"total_reading_seconds"`
	Books          []BookExport `json:"books"`
}

// BuildLibraryExport merges reading books and per-book bookmarks into a consistent export bundle.
func BuildLibraryExport(account string, books []api.ReadingBook, bookmarksByBook map[string][]api.Bookmark, now time.Time) *LibraryExport {
	out := &LibraryExport{
		ExportedAt: now.UTC().Format(time.RFC3339),
		Account:    account,
		Books:      make([]BookExport, 0, len(books)),
	}
	seen := make(map[string]bool, len(books))
	for _, b := range books {
		seen[b.BookName] = true
		bms := bookmarksByBook[b.BookName]
		if bms == nil {
			bms = []api.Bookmark{}
		}
		out.Books = append(out.Books, BookExport{
			Book:      b,
			Bookmarks: bms,
		})
		out.TotalBooks++
		if b.IsFinished {
			out.FinishedBooks++
		} else {
			out.ReadingBooks++
		}
		out.TotalBookmarks += len(bms)
		out.TotalSeconds += b.DurationSeconds
	}
	// Include any bookmarked books not present in the reading list.
	var extraNames []string
	for name := range bookmarksByBook {
		if !seen[name] {
			extraNames = append(extraNames, name)
		}
	}
	sort.Strings(extraNames)
	for _, name := range extraNames {
		bms := bookmarksByBook[name]
		out.Books = append(out.Books, BookExport{
			Book:      api.ReadingBook{BookName: name, BookmarkCount: len(bms)},
			Bookmarks: bms,
		})
		out.TotalBooks++
		out.ReadingBooks++
		out.TotalBookmarks += len(bms)
	}
	return out
}

// RenderJSON formats LibraryExport as pretty-printed JSON.
func RenderJSON(lib *LibraryExport) ([]byte, error) {
	b, err := json.MarshalIndent(lib, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// RenderMarkdown formats the full library export as a single Obsidian/Notion-ready Markdown document.
func RenderMarkdown(lib *LibraryExport) string {
	var sb strings.Builder
	sb.WriteString("---\n")
	sb.WriteString("title: XTEINK Reading Progress & Bookmarks\n")
	if lib.Account != "" {
		sb.WriteString(fmt.Sprintf("account: %q\n", lib.Account))
	}
	sb.WriteString(fmt.Sprintf("exported_at: %q\n", lib.ExportedAt))
	sb.WriteString(fmt.Sprintf("total_books: %d\n", lib.TotalBooks))
	sb.WriteString(fmt.Sprintf("finished_books: %d\n", lib.FinishedBooks))
	sb.WriteString(fmt.Sprintf("total_bookmarks: %d\n", lib.TotalBookmarks))
	sb.WriteString(fmt.Sprintf("total_reading_time: %q\n", FormatDuration(lib.TotalSeconds)))
	sb.WriteString("---\n\n")

	sb.WriteString("# XTEINK Reading Library & Bookmarks\n\n")
	sb.WriteString(fmt.Sprintf("- **Exported:** %s\n", lib.ExportedAt))
	sb.WriteString(fmt.Sprintf("- **Books:** %d (%d finished, %d in progress)\n", lib.TotalBooks, lib.FinishedBooks, lib.ReadingBooks))
	sb.WriteString(fmt.Sprintf("- **Total Reading Time:** %s\n", FormatDuration(lib.TotalSeconds)))
	sb.WriteString(fmt.Sprintf("- **Bookmarks / Excerpts:** %d\n\n", lib.TotalBookmarks))

	sb.WriteString("## Reading Progress Summary\n\n")
	sb.WriteString("| Book | Progress | Time | Status | Bookmarks | Last Read |\n")
	sb.WriteString("| --- | ---: | ---: | --- | ---: | --- |\n")
	for _, item := range lib.Books {
		status := "Reading"
		if item.Book.IsFinished {
			status = "Finished"
		}
		lastRead := shortDate(item.Book.LastReadAt)
		if lastRead == "-" {
			lastRead = shortDate(item.Book.LastBookmarkAt)
		}
		title := escapeMDTable(CleanBookTitle(item.Book.BookName))
		sb.WriteString(fmt.Sprintf("| %s | %d%% | %s | %s | %d | %s |\n",
			title,
			item.Book.ProgressPercent,
			FormatDuration(item.Book.DurationSeconds),
			status,
			len(item.Bookmarks),
			lastRead,
		))
	}
	sb.WriteString("\n")

	hasAnyBookmarks := false
	for _, item := range lib.Books {
		if len(item.Bookmarks) == 0 {
			continue
		}
		if !hasAnyBookmarks {
			sb.WriteString("## Bookmarks & Excerpts\n\n")
			hasAnyBookmarks = true
		}
		writeBookSection(&sb, item, false)
	}
	return sb.String()
}

// RenderBookMarkdown formats a single book as a standalone Markdown note with YAML frontmatter.
func RenderBookMarkdown(item BookExport, exportedAt string) string {
	var sb strings.Builder
	title := CleanBookTitle(item.Book.BookName)
	sb.WriteString("---\n")
	sb.WriteString(fmt.Sprintf("title: %q\n", title))
	sb.WriteString(fmt.Sprintf("source_file: %q\n", item.Book.BookName))
	sb.WriteString(fmt.Sprintf("progress_percent: %d\n", item.Book.ProgressPercent))
	sb.WriteString(fmt.Sprintf("reading_time: %q\n", FormatDuration(item.Book.DurationSeconds)))
	sb.WriteString(fmt.Sprintf("finished: %t\n", item.Book.IsFinished))
	if item.Book.LastReadAt != "" {
		sb.WriteString(fmt.Sprintf("last_read_at: %q\n", item.Book.LastReadAt))
	}
	sb.WriteString(fmt.Sprintf("bookmark_count: %d\n", len(item.Bookmarks)))
	sb.WriteString(fmt.Sprintf("exported_at: %q\n", exportedAt))
	sb.WriteString("---\n\n")
	writeBookSection(&sb, item, true)
	return sb.String()
}

// WriteSplitMarkdown writes one Markdown file per book plus an INDEX.md into outDir.
func WriteSplitMarkdown(lib *LibraryExport, outDir string) ([]string, error) {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, fmt.Errorf("create export directory %s: %w", outDir, err)
	}
	var written []string

	indexPath := filepath.Join(outDir, "INDEX.md")
	if err := os.WriteFile(indexPath, []byte(RenderMarkdown(lib)), 0o644); err != nil {
		return nil, err
	}
	written = append(written, indexPath)

	used := map[string]int{}
	for _, item := range lib.Books {
		slug := slugify(CleanBookTitle(item.Book.BookName))
		used[slug]++
		if used[slug] > 1 {
			slug = fmt.Sprintf("%s-%d", slug, used[slug])
		}
		fp := filepath.Join(outDir, slug+".md")
		content := RenderBookMarkdown(item, lib.ExportedAt)
		if err := os.WriteFile(fp, []byte(content), 0o644); err != nil {
			return nil, err
		}
		written = append(written, fp)
	}
	return written, nil
}

func writeBookSection(sb *strings.Builder, item BookExport, topLevel bool) {
	title := CleanBookTitle(item.Book.BookName)
	if topLevel {
		sb.WriteString("# " + title + "\n\n")
	} else {
		sb.WriteString("### " + title + "\n\n")
	}
	status := "Reading"
	if item.Book.IsFinished {
		status = "Finished"
	}
	sb.WriteString(fmt.Sprintf("- **Progress:** %d%% (%s) · **Time:** %s",
		item.Book.ProgressPercent, status, FormatDuration(item.Book.DurationSeconds)))
	if item.Book.LastReadAt != "" {
		sb.WriteString(fmt.Sprintf(" · **Last Read:** %s", shortDate(item.Book.LastReadAt)))
	}
	sb.WriteString("\n\n")

	if len(item.Bookmarks) == 0 {
		sb.WriteString("_No bookmarks saved._\n\n")
		return
	}
	for _, bm := range item.Bookmarks {
		header := strings.TrimSpace(bm.ChapterTitle)
		if header == "" && bm.ChapterIndex > 0 {
			header = fmt.Sprintf("Chapter %d", bm.ChapterIndex)
		}
		metaParts := []string{}
		if header != "" {
			metaParts = append(metaParts, header)
		}
		if d := shortDate(bm.CreatedAt); d != "-" {
			metaParts = append(metaParts, d)
		}
		if len(metaParts) > 0 {
			sb.WriteString(fmt.Sprintf("**%s**\n\n", strings.Join(metaParts, " · ")))
		}
		content := strings.TrimSpace(bm.Content)
		if content == "" {
			content = "(bookmark location)"
		}
		for _, line := range strings.Split(content, "\n") {
			sb.WriteString("> " + strings.TrimSpace(line) + "\n")
		}
		sb.WriteString("\n")
	}
}

var (
	timestampSuffixRe = regexp.MustCompile(`_\d{8}_\d{4}(?:_XT)?$`)
	nonSlugRe         = regexp.MustCompile(`[^a-zA-Z0-9]+`)
)

// CleanBookTitle strips file extension and XT-Cloud timestamp suffixes for readable headings.
func CleanBookTitle(bookName string) string {
	name := strings.TrimSpace(bookName)
	ext := filepath.Ext(name)
	if ext != "" && len(ext) <= 6 {
		name = strings.TrimSuffix(name, ext)
	}
	name = timestampSuffixRe.ReplaceAllString(name, "")
	return strings.TrimSpace(name)
}

// FormatDuration formats reading duration seconds into a concise human string.
func FormatDuration(sec int64) string {
	if sec <= 0 {
		return "0m"
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	if h > 0 {
		return fmt.Sprintf("%dh %02dm", h, m)
	}
	if m > 0 {
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%ds", sec)
}

func shortDate(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 10 {
		return s[:10]
	}
	return "-"
}

func escapeMDTable(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "|", `\|`), "\n", " ")
}

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = nonSlugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		return "book"
	}
	if len(s) > 72 {
		s = strings.TrimRight(s[:72], "-")
	}
	return s
}
