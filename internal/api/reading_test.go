package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListAllReadingBooksPagination(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/reading/my/books" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("Device-Id") != "" {
			t.Fatalf("reading endpoint should skip Device-Id header")
		}
		page := r.URL.Query().Get("page")
		if page == "1" {
			_ = json.NewEncoder(w).Encode(ReadingBooksResponse{
				Success:       true,
				Total:         2,
				ReadingCount:  1,
				FinishedCount: 1,
				Page:          1,
				Pages:         2,
				PerPage:       1,
				Books:         []ReadingBook{{BookName: "Book One.epub", ProgressPercent: 50}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(ReadingBooksResponse{
			Success: true,
			Total:   2,
			Page:    2,
			Pages:   2,
			PerPage: 1,
			Books:   []ReadingBook{{BookName: "Book Two.epub", ProgressPercent: 100, IsFinished: true}},
		})
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok")
	res, err := c.ListAllReadingBooks(context.Background())
	if err != nil {
		t.Fatalf("ListAllReadingBooks failed: %v", err)
	}
	if len(res.Books) != 2 || res.Books[0].BookName != "Book One.epub" || res.Books[1].BookName != "Book Two.epub" {
		t.Fatalf("unexpected books: %+v", res.Books)
	}
}

func TestGetAllBookBookmarksFiltersEmptyAndSentinel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/reading/my/bookmarks/detail" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(BookmarkDetailResponse{
			Success:        true,
			BookName:       "Dune.epub",
			Page:           1,
			Pages:          1,
			TotalBookmarks: 3,
			Bookmarks: []Bookmark{
				{ID: "1", ChapterTitle: "Ch 1", Content: "Fear is the mind-killer."},
				{ID: "2", ChapterTitle: "Ch 2", Content: ""},
				{ID: "3", ChapterTitle: "Ch 3", Content: "(本章结束)"},
			},
		})
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok")
	filtered, err := c.GetAllBookBookmarks(context.Background(), "Dune.epub", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered) != 1 || filtered[0].ID != "1" {
		t.Fatalf("expected 1 meaningful bookmark, got %+v", filtered)
	}

	all, err := c.GetAllBookBookmarks(context.Background(), "Dune.epub", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("expected 3 bookmarks with includeEmpty=true, got %d", len(all))
	}
}
