package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const endOfChapterSentinel = "(本章结束)"

// ReadingBook represents an item from GET /api/v1/reading/my/books or /bookmarks.
type ReadingBook struct {
	BookContentID   string `json:"book_content_id,omitempty"`
	BookFormat      string `json:"book_format,omitempty"`
	BookKey         string `json:"book_key,omitempty"`
	BookName        string `json:"book_name"`
	CoverURL        string `json:"cover_url,omitempty"`
	DurationSeconds int64  `json:"duration_seconds"`
	IsFinished      bool   `json:"is_finished"`
	ProgressPercent int    `json:"progress_percent"`
	StartedAt       string `json:"started_at,omitempty"`
	LastReadAt      string `json:"last_read_at,omitempty"`
	LastUploadedAt  string `json:"last_uploaded_at,omitempty"`
	UploadCount     int    `json:"upload_count,omitempty"`
	BookmarkCount   int    `json:"bookmark_count,omitempty"`
	FirstBookmarkAt string `json:"first_bookmark_at,omitempty"`
	LastBookmarkAt  string `json:"last_bookmark_at,omitempty"`
}

// ReadingBooksResponse wraps GET /api/v1/reading/my/books.
type ReadingBooksResponse struct {
	Success       bool          `json:"success"`
	Books         []ReadingBook `json:"books"`
	FinishedCount int           `json:"finished_count"`
	ReadingCount  int           `json:"reading_count"`
	Total         int           `json:"total"`
	Page          int           `json:"page"`
	Pages         int           `json:"pages"`
	PerPage       int           `json:"per_page"`
}

// BookmarkBooksResponse wraps GET /api/v1/reading/my/bookmarks.
type BookmarkBooksResponse struct {
	Success        bool          `json:"success"`
	Books          []ReadingBook `json:"books"`
	TotalBooks     int           `json:"total_books"`
	TotalBookmarks int           `json:"total_bookmarks"`
	Total          int           `json:"total"`
	Page           int           `json:"page"`
	Pages          int           `json:"pages"`
	PerPage        int           `json:"per_page"`
}

// Bookmark represents a single highlight/bookmark entry from GET /api/v1/reading/my/bookmarks/detail.
type Bookmark struct {
	ID                string `json:"id"`
	BookName          string `json:"book_name,omitempty"`
	ChapterIndex      int    `json:"chapter_index"`
	ChapterIDPosition int    `json:"chapter_id_position,omitempty"`
	ChapterPath       string `json:"chapter_path,omitempty"`
	ChapterTitle      string `json:"chapter_title,omitempty"`
	Content           string `json:"content"`
	Position          int64  `json:"position,omitempty"`
	SortOrder         int    `json:"sort_order,omitempty"`
	CreatedAt         string `json:"created_at,omitempty"`
	UpdatedAt         string `json:"updated_at,omitempty"`
	UploadedAt        string `json:"uploaded_at,omitempty"`
}

// HasMeaningfulContent matches XT-Cloud's bookmark filter (non-empty and not the chapter-end sentinel).
func (b Bookmark) HasMeaningfulContent() bool {
	c := strings.TrimSpace(b.Content)
	return c != "" && c != endOfChapterSentinel
}

// BookmarkDetailResponse wraps GET /api/v1/reading/my/bookmarks/detail.
type BookmarkDetailResponse struct {
	Success        bool       `json:"success"`
	BookName       string     `json:"book_name"`
	Bookmarks      []Bookmark `json:"bookmarks"`
	Hidden         bool       `json:"hidden,omitempty"`
	TotalBookmarks int        `json:"total_bookmarks"`
	Page           int        `json:"page"`
	Pages          int        `json:"pages"`
	PerPage        int        `json:"per_page"`
}

// ListReadingBooks fetches one page of the user's reading library and progress.
func (c *Client) ListReadingBooks(ctx context.Context, page, perPage int) (*ReadingBooksResponse, error) {
	q := paginationQuery(page, perPage)
	var resp ReadingBooksResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/reading/my/books", nil, &resp, requestOptions{
		skipDeviceHeader: true,
		query:            q,
		maxRetries:       2,
	}); err != nil {
		return nil, err
	}
	return &resp, nil
}

// ListAllReadingBooks paginates through the user's entire reading library.
func (c *Client) ListAllReadingBooks(ctx context.Context) (*ReadingBooksResponse, error) {
	first, err := c.ListReadingBooks(ctx, 1, 100)
	if err != nil {
		return nil, err
	}
	all := make([]ReadingBook, 0, maxInt(first.Total, len(first.Books)))
	all = append(all, first.Books...)
	for p := 2; p <= first.Pages; p++ {
		next, err := c.ListReadingBooks(ctx, p, 100)
		if err != nil {
			return nil, err
		}
		all = append(all, next.Books...)
	}
	first.Books = all
	first.Page = 1
	first.PerPage = len(all)
	return first, nil
}

// ListBookmarkBooks fetches one page of books that contain bookmarks.
func (c *Client) ListBookmarkBooks(ctx context.Context, page, perPage int) (*BookmarkBooksResponse, error) {
	q := paginationQuery(page, perPage)
	var resp BookmarkBooksResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/reading/my/bookmarks", nil, &resp, requestOptions{
		skipDeviceHeader: true,
		query:            q,
		maxRetries:       2,
	}); err != nil {
		return nil, err
	}
	return &resp, nil
}

// ListAllBookmarkBooks paginates through all books with bookmarks.
func (c *Client) ListAllBookmarkBooks(ctx context.Context) (*BookmarkBooksResponse, error) {
	first, err := c.ListBookmarkBooks(ctx, 1, 100)
	if err != nil {
		return nil, err
	}
	all := make([]ReadingBook, 0, maxInt(first.TotalBooks, len(first.Books)))
	all = append(all, first.Books...)
	for p := 2; p <= first.Pages; p++ {
		next, err := c.ListBookmarkBooks(ctx, p, 100)
		if err != nil {
			return nil, err
		}
		all = append(all, next.Books...)
	}
	first.Books = all
	first.Page = 1
	first.PerPage = len(all)
	return first, nil
}

// GetBookBookmarks fetches one page of bookmarks for a specific book_name.
func (c *Client) GetBookBookmarks(ctx context.Context, bookName string, page, perPage int) (*BookmarkDetailResponse, error) {
	q := paginationQuery(page, perPage)
	q.Set("book_name", bookName)
	var resp BookmarkDetailResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/reading/my/bookmarks/detail", nil, &resp, requestOptions{
		skipDeviceHeader: true,
		query:            q,
		maxRetries:       2,
	}); err != nil {
		return nil, err
	}
	return &resp, nil
}

// GetAllBookBookmarks fetches all bookmarks for a specific book_name.
func (c *Client) GetAllBookBookmarks(ctx context.Context, bookName string, includeEmpty bool) ([]Bookmark, error) {
	first, err := c.GetBookBookmarks(ctx, bookName, 1, 100)
	if err != nil {
		return nil, err
	}
	raw := make([]Bookmark, 0, maxInt(first.TotalBookmarks, len(first.Bookmarks)))
	raw = append(raw, first.Bookmarks...)
	for p := 2; p <= first.Pages; p++ {
		next, err := c.GetBookBookmarks(ctx, bookName, p, 100)
		if err != nil {
			return nil, err
		}
		raw = append(raw, next.Bookmarks...)
	}
	if includeEmpty {
		return raw, nil
	}
	filtered := make([]Bookmark, 0, len(raw))
	for _, b := range raw {
		if b.HasMeaningfulContent() {
			filtered = append(filtered, b)
		}
	}
	return filtered, nil
}

func paginationQuery(page, perPage int) url.Values {
	q := url.Values{}
	if page > 0 {
		q.Set("page", strconv.Itoa(page))
	}
	if perPage > 0 {
		q.Set("per_page", strconv.Itoa(perPage))
	}
	return q
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
