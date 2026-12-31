package api

import (
	"mime"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var invalidFileChars = regexp.MustCompile(`[\\/:*?"<>|]`)

// FileRoute describes the XT-Cloud upload prefix, default save directory, and MIME type for a file.
type FileRoute struct {
	Prefix      string
	DefaultDir  string
	ContentType string
}

// SanitizeFilename mirrors XT-Cloud's pushFileName rules for filesystem-safe names on the reader.
func SanitizeFilename(name string) string {
	name = strings.TrimSpace(filepath.Base(name))
	name = invalidFileChars.ReplaceAllString(name, "_")
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "note_" + time.Now().Format("20060102_1504") + ".txt"
	}
	return name
}

// RouteForFilename determines upload prefix, default save directory, and content type from extension.
func RouteForFilename(filename string) FileRoute {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(filename), "."))
	switch ext {
	case "xtapp":
		return FileRoute{
			Prefix:      "uploads/book",
			DefaultDir:  "/Pushed Apps",
			ContentType: "application/octet-stream",
		}
	case "epub":
		return FileRoute{
			Prefix:      "uploads/book",
			DefaultDir:  "/Pushed Books",
			ContentType: "application/epub+zip",
		}
	case "pdf":
		return FileRoute{
			Prefix:      "uploads/book",
			DefaultDir:  "/Pushed Books",
			ContentType: "application/pdf",
		}
	case "txt", "md":
		return FileRoute{
			Prefix:      "uploads/book",
			DefaultDir:  "/Pushed Books",
			ContentType: "text/plain",
		}
	case "mobi", "azw3", "xtc", "xtch", "xtcz":
		return FileRoute{
			Prefix:      "uploads/book",
			DefaultDir:  "/Pushed Books",
			ContentType: "application/octet-stream",
		}
	case "ttf":
		return FileRoute{
			Prefix:      "uploads/font",
			DefaultDir:  "/Pushed Fonts",
			ContentType: "font/ttf",
		}
	case "otf":
		return FileRoute{
			Prefix:      "uploads/font",
			DefaultDir:  "/Pushed Fonts",
			ContentType: "font/otf",
		}
	case "xtf", "xtsf":
		return FileRoute{
			Prefix:      "uploads/font",
			DefaultDir:  "/Pushed Fonts",
			ContentType: "application/octet-stream",
		}
	case "png":
		return FileRoute{
			Prefix:      "uploads/image",
			DefaultDir:  "/Pushed Images",
			ContentType: "image/png",
		}
	case "jpg", "jpeg":
		return FileRoute{
			Prefix:      "uploads/image",
			DefaultDir:  "/Pushed Images",
			ContentType: "image/jpeg",
		}
	case "bmp":
		return FileRoute{
			Prefix:      "uploads/image",
			DefaultDir:  "/Pushed Images",
			ContentType: "image/bmp",
		}
	case "webp":
		return FileRoute{
			Prefix:      "uploads/image",
			DefaultDir:  "/Pushed Images",
			ContentType: "image/webp",
		}
	case "xtg", "xth", "bin":
		return FileRoute{
			Prefix:      "uploads/image",
			DefaultDir:  "/Pushed Images",
			ContentType: "application/octet-stream",
		}
	default:
		ct := mime.TypeByExtension("." + ext)
		if ct == "" {
			ct = "application/octet-stream"
		}
		if semi := strings.IndexByte(ct, ';'); semi >= 0 {
			ct = strings.TrimSpace(ct[:semi])
		}
		return FileRoute{
			Prefix:      "uploads/book",
			DefaultDir:  "/Pushed Books",
			ContentType: ct,
		}
	}
}

// ResolveSavePath builds the destination path on the e-reader.
// If overrideTo is empty, it uses route.DefaultDir + "/" + filename.
// If overrideTo looks like a directory (ends with "/" or has no file extension), filename is appended.
func ResolveSavePath(filename string, route FileRoute, overrideTo string) string {
	cleanName := SanitizeFilename(filename)
	to := strings.TrimSpace(overrideTo)
	if to == "" {
		return path.Join(route.DefaultDir, cleanName)
	}
	if !strings.HasPrefix(to, "/") {
		to = "/" + to
	}
	if strings.HasSuffix(to, "/") || filepath.Ext(to) == "" {
		return path.Join(to, cleanName)
	}
	return path.Clean(to)
}

// BuildTextFilename builds a clean .txt filename for pasted/piped text.
func BuildTextFilename(title string, now time.Time) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return "Note_" + now.Format("20060102_1504") + ".txt"
	}
	clean := SanitizeFilename(title)
	if !strings.HasSuffix(strings.ToLower(clean), ".txt") {
		clean += ".txt"
	}
	return clean
}
