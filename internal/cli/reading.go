package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ewijaya/xteink-cli/internal/api"
	"github.com/ewijaya/xteink-cli/internal/auth"
	"github.com/ewijaya/xteink-cli/internal/export"
	"github.com/ewijaya/xteink-cli/internal/output"
	"github.com/spf13/cobra"
)

func newBooksCmd(app *App) *cobra.Command {
	var (
		finishedOnly bool
		readingOnly  bool
		search       string
		allPages     bool
		page         int
		limit        int
	)

	cmd := &cobra.Command{
		Use:     "books",
		Aliases: []string{"book", "bookshelf", "progress"},
		Short:   "View your XT-Cloud reading library, progress, and reading time",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), 45*time.Second)
			defer cancel()

			_, creds, client, _, err := app.loadConfigAndClient(true)
			if err != nil {
				return err
			}

			var resp *api.ReadingBooksResponse
			if err := app.withAutoRelogin(ctx, client, creds, func() error {
				var lErr error
				if allPages || search != "" || finishedOnly || readingOnly {
					resp, lErr = client.ListAllReadingBooks(ctx)
				} else {
					resp, lErr = client.ListReadingBooks(ctx, page, limit)
				}
				return lErr
			}); err != nil {
				return mapError(err)
			}

			q := strings.ToLower(strings.TrimSpace(search))
			filtered := make([]api.ReadingBook, 0, len(resp.Books))
			for _, b := range resp.Books {
				if finishedOnly && !b.IsFinished {
					continue
				}
				if readingOnly && b.IsFinished {
					continue
				}
				if q != "" && !strings.Contains(strings.ToLower(b.BookName), q) {
					continue
				}
				filtered = append(filtered, b)
			}

			if app.JSON {
				return output.WriteJSON(app.Stdout, map[string]any{
					"total":          resp.Total,
					"finished_count": resp.FinishedCount,
					"reading_count":  resp.ReadingCount,
					"shown":          len(filtered),
					"books":          filtered,
				})
			}

			if len(filtered) == 0 {
				fmt.Fprintln(app.Stdout, "No matching books found.")
				return nil
			}
			tw := tabwriter.NewWriter(app.Stdout, 0, 2, 2, ' ', 0)
			fmt.Fprintln(tw, "PROGRESS\tTIME\tSTATUS\tLAST_READ\tBOOK")
			for _, b := range filtered {
				status := "reading"
				if b.IsFinished {
					status = "finished"
				}
				fmt.Fprintf(tw, "%3d%%\t%s\t%s\t%s\t%s\n",
					b.ProgressPercent,
					export.FormatDuration(b.DurationSeconds),
					status,
					formatTimeShort(b.LastReadAt),
					export.CleanBookTitle(b.BookName),
				)
			}
			_ = tw.Flush()
			fmt.Fprintf(app.Stderr, "\nShowing %d of %d books (%d finished, %d reading)\n",
				len(filtered), resp.Total, resp.FinishedCount, resp.ReadingCount)
			return nil
		},
	}

	cmd.Flags().BoolVar(&finishedOnly, "finished", false, "Show only finished books")
	cmd.Flags().BoolVar(&readingOnly, "reading", false, "Show only books currently in progress")
	cmd.Flags().StringVarP(&search, "search", "q", "", "Filter books by title substring")
	cmd.Flags().BoolVar(&allPages, "all", false, "Fetch all pages instead of just one page")
	cmd.Flags().IntVar(&page, "page", 1, "Page number")
	cmd.Flags().IntVar(&limit, "limit", 20, "Books per page")
	return cmd
}

func newBookmarksCmd(app *App) *cobra.Command {
	var includeEmpty bool

	cmd := &cobra.Command{
		Use:     "bookmarks [book-query]",
		Aliases: []string{"bookmark", "notes", "notebooks"},
		Short:   "List bookmarked books or inspect bookmarks/excerpts for a book",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), 45*time.Second)
			defer cancel()

			_, creds, client, _, err := app.loadConfigAndClient(true)
			if err != nil {
				return err
			}

			var bmBooks *api.BookmarkBooksResponse
			if err := app.withAutoRelogin(ctx, client, creds, func() error {
				var lErr error
				bmBooks, lErr = client.ListAllBookmarkBooks(ctx)
				return lErr
			}); err != nil {
				return mapError(err)
			}

			if len(args) == 0 {
				if app.JSON {
					return output.WriteJSON(app.Stdout, bmBooks)
				}
				if len(bmBooks.Books) == 0 {
					fmt.Fprintln(app.Stdout, "No bookmarks found.")
					return nil
				}
				tw := tabwriter.NewWriter(app.Stdout, 0, 2, 2, ' ', 0)
				fmt.Fprintln(tw, "BOOKMARKS\tPROGRESS\tLAST_BOOKMARK\tBOOK")
				for _, b := range bmBooks.Books {
					fmt.Fprintf(tw, "%d\t%3d%%\t%s\t%s\n",
						b.BookmarkCount,
						b.ProgressPercent,
						formatTimeShort(b.LastBookmarkAt),
						export.CleanBookTitle(b.BookName),
					)
				}
				return tw.Flush()
			}

			query := strings.TrimSpace(args[0])
			matched := findBookByQuery(bmBooks.Books, query)
			bookName := query
			if matched != nil {
				bookName = matched.BookName
			}

			var items []api.Bookmark
			if err := app.withAutoRelogin(ctx, client, creds, func() error {
				var gErr error
				items, gErr = client.GetAllBookBookmarks(ctx, bookName, includeEmpty)
				return gErr
			}); err != nil {
				return mapError(err)
			}

			if app.JSON {
				return output.WriteJSON(app.Stdout, map[string]any{
					"book_name": bookName,
					"book":      matched,
					"count":     len(items),
					"bookmarks": items,
				})
			}

			fmt.Fprintf(app.Stdout, "%s (%d bookmarks)\n\n", export.CleanBookTitle(bookName), len(items))
			if len(items) == 0 {
				fmt.Fprintln(app.Stdout, "No bookmarks with text content found (try --include-empty).")
				return nil
			}
			for i, bm := range items {
				hdr := strings.TrimSpace(bm.ChapterTitle)
				if hdr == "" && bm.ChapterIndex > 0 {
					hdr = fmt.Sprintf("Chapter %d", bm.ChapterIndex)
				}
				fmt.Fprintf(app.Stdout, "%d. [%s] %s\n", i+1, formatTimeShort(bm.CreatedAt), hdr)
				content := strings.TrimSpace(bm.Content)
				if content == "" {
					content = "(bookmark location)"
				}
				fmt.Fprintf(app.Stdout, "   %s\n\n", content)
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&includeEmpty, "include-empty", false, "Include location-only bookmarks without text excerpts")
	return cmd
}

func newExportCmd(app *App) *cobra.Command {
	var (
		format        string
		outPath       string
		bookFilter    string
		split         bool
		bookmarksOnly bool
		includeEmpty  bool
	)

	cmd := &cobra.Command{
		Use:   "export",
		Short: "Export reading progress, bookmarks, and excerpts to Markdown or JSON",
		Long: `Export your XT-Cloud reading library, progress, and bookmarks to Markdown (Obsidian/Notion-ready) or JSON.

Examples:
  xteink export --out reading-notes.md
  xteink export --split --out ./reading-vault
  xteink export --format json --out library.json
  xteink export --book "Monte Cristo" --out monte-cristo.md
  xteink export --bookmarks-only`,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmtLower := strings.ToLower(strings.TrimSpace(format))
			if fmtLower == "markdown" {
				fmtLower = "md"
			}
			if fmtLower != "md" && fmtLower != "json" {
				return output.NewError(output.ExitUsage, "invalid_format", fmt.Sprintf("unsupported --format %q (use md or json)", format), nil)
			}
			if split && fmtLower != "md" {
				return output.NewError(output.ExitUsage, "invalid_flag_combo", "--split is only supported with --format md", nil)
			}
			if split && strings.TrimSpace(outPath) == "" {
				return output.NewError(output.ExitUsage, "missing_out", "--split requires --out <directory>", nil)
			}

			ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Minute)
			defer cancel()

			cfg, creds, client, _, err := app.loadConfigAndClient(true)
			if err != nil {
				return err
			}

			lib, err := collectLibraryExport(ctx, app, cfg.Nickname, creds, client, bookFilter, bookmarksOnly, includeEmpty)
			if err != nil {
				return err
			}

			if split {
				files, wErr := export.WriteSplitMarkdown(lib, outPath)
				if wErr != nil {
					return output.NewError(output.ExitError, "write_failed", wErr.Error(), wErr)
				}
				if app.JSON {
					return output.WriteJSON(app.Stdout, map[string]any{
						"format":          "md",
						"split":           true,
						"out_dir":         outPath,
						"files_written":   len(files),
						"total_books":     lib.TotalBooks,
						"total_bookmarks": lib.TotalBookmarks,
					})
				}
				fmt.Fprintf(app.Stdout, "Exported %d books (%d bookmarks) as %d Markdown files to %s\n",
					lib.TotalBooks, lib.TotalBookmarks, len(files), outPath)
				return nil
			}

			var rendered []byte
			if fmtLower == "json" {
				rendered, err = export.RenderJSON(lib)
				if err != nil {
					return output.NewError(output.ExitError, "render_failed", err.Error(), err)
				}
			} else {
				rendered = []byte(export.RenderMarkdown(lib))
			}

			if strings.TrimSpace(outPath) == "" {
				if app.JSON && fmtLower == "json" {
					return output.WriteJSON(app.Stdout, lib)
				}
				_, err = app.Stdout.Write(rendered)
				return err
			}

			if dir := filepath.Dir(outPath); dir != "" && dir != "." {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					return output.NewError(output.ExitError, "mkdir_failed", err.Error(), err)
				}
			}
			if err := os.WriteFile(outPath, rendered, 0o644); err != nil {
				return output.NewError(output.ExitError, "write_failed", err.Error(), err)
			}
			if app.JSON {
				return output.WriteJSON(app.Stdout, map[string]any{
					"format":          fmtLower,
					"out":             outPath,
					"bytes":           len(rendered),
					"total_books":     lib.TotalBooks,
					"total_bookmarks": lib.TotalBookmarks,
				})
			}
			fmt.Fprintf(app.Stdout, "Exported %d books (%d bookmarks) to %s (%d bytes)\n",
				lib.TotalBooks, lib.TotalBookmarks, outPath, len(rendered))
			return nil
		},
	}

	cmd.Flags().StringVarP(&format, "format", "f", "md", "Output format: md or json")
	cmd.Flags().StringVarP(&outPath, "out", "o", "", "Output file path (or directory when --split is used; defaults to stdout)")
	cmd.Flags().StringVar(&bookFilter, "book", "", "Only export books matching this title substring")
	cmd.Flags().BoolVar(&split, "split", false, "Write one Markdown file per book plus INDEX.md into --out directory")
	cmd.Flags().BoolVar(&bookmarksOnly, "bookmarks-only", false, "Include only books that have bookmarks")
	cmd.Flags().BoolVar(&includeEmpty, "include-empty", false, "Include location-only bookmarks without text excerpts")
	return cmd
}

func collectLibraryExport(
	ctx context.Context,
	app *App,
	account string,
	creds *auth.Credentials,
	client *api.Client,
	bookFilter string,
	bookmarksOnly bool,
	includeEmpty bool,
) (*export.LibraryExport, error) {
	q := strings.ToLower(strings.TrimSpace(bookFilter))

	var bmResp *api.BookmarkBooksResponse
	if err := app.withAutoRelogin(ctx, client, creds, func() error {
		var lErr error
		bmResp, lErr = client.ListAllBookmarkBooks(ctx)
		return lErr
	}); err != nil {
		return nil, mapError(err)
	}

	var books []api.ReadingBook
	if bookmarksOnly {
		books = bmResp.Books
	} else {
		allResp, rErr := client.ListAllReadingBooks(ctx)
		if rErr != nil {
			return nil, mapError(rErr)
		}
		books = allResp.Books
	}

	if q != "" {
		var kept []api.ReadingBook
		for _, b := range books {
			if strings.Contains(strings.ToLower(b.BookName), q) {
				kept = append(kept, b)
			}
		}
		books = kept
	}

	// Build set of books known to have bookmarks so we only fetch bookmark details where needed.
	bmBookNames := map[string]bool{}
	for _, b := range bmResp.Books {
		if q == "" || strings.Contains(strings.ToLower(b.BookName), q) {
			bmBookNames[b.BookName] = true
		}
	}

	bookmarksByBook := map[string][]api.Bookmark{}
	for name := range bmBookNames {
		items, gErr := client.GetAllBookBookmarks(ctx, name, includeEmpty)
		if gErr != nil {
			return nil, mapError(gErr)
		}
		if len(items) > 0 {
			bookmarksByBook[name] = items
		}
	}

	return export.BuildLibraryExport(account, books, bookmarksByBook, time.Now()), nil
}

func findBookByQuery(books []api.ReadingBook, query string) *api.ReadingBook {
	lower := strings.ToLower(strings.TrimSpace(query))
	for i := range books {
		if strings.EqualFold(books[i].BookName, query) || strings.EqualFold(export.CleanBookTitle(books[i].BookName), query) {
			return &books[i]
		}
	}
	for i := range books {
		if strings.Contains(strings.ToLower(books[i].BookName), lower) {
			return &books[i]
		}
	}
	return nil
}
