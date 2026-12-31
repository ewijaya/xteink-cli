package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ewijaya/xteink-cli/internal/api"
	"github.com/ewijaya/xteink-cli/internal/export"
	"github.com/ewijaya/xteink-cli/internal/mcp"
	"github.com/ewijaya/xteink-cli/internal/wallpaper"
	"github.com/spf13/cobra"
)

func newMCPCmd(app *App) *cobra.Command {
	var (
		readOnly bool
		allowDir string
	)

	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Run the local stdio MCP server for AI agents (Claude Code, Codex, etc.)",
		Long: `Start a local Model Context Protocol (MCP) server over stdio.

By design, the MCP server exposes NO login tool so your credentials never enter
agent chat logs. Sign in once in your terminal with ` + "`xteink login`" + ` first.

Examples:
  claude mcp add -s user xteink -- xteink mcp
  codex mcp add xteink -- xteink mcp
  xteink mcp --allow-dir ~/Books --read-only`,
		RunE: func(cmd *cobra.Command, args []string) error {
			svc := &mcpServiceAdapter{app: app}
			srv := mcp.NewServer(svc, mcp.Options{
				ReadOnly: readOnly,
				AllowDir: allowDir,
			})
			return srv.ServeStdio(cmd.Context(), app.Stdin, app.Stdout)
		},
	}

	cmd.Flags().BoolVar(&readOnly, "read-only", false, "Expose only read tools (whoami, list_devices, list_tasks)")
	cmd.Flags().StringVar(&allowDir, "allow-dir", "", "Restrict send_file to paths inside this directory")
	return cmd
}

type mcpServiceAdapter struct {
	app *App
}

func (m *mcpServiceAdapter) WhoAmI(ctx context.Context) (*api.User, error) {
	_, creds, client, _, err := m.app.loadConfigAndClient(true)
	if err != nil {
		return nil, err
	}
	var u *api.User
	err = m.app.withAutoRelogin(ctx, client, creds, func() error {
		var uErr error
		u, uErr = client.GetMe(ctx)
		return uErr
	})
	return u, mapError(err)
}

func (m *mcpServiceAdapter) ListDevices(ctx context.Context) ([]api.Device, error) {
	_, creds, client, _, err := m.app.loadConfigAndClient(true)
	if err != nil {
		return nil, err
	}
	var devs []api.Device
	err = m.app.withAutoRelogin(ctx, client, creds, func() error {
		var lErr error
		devs, lErr = client.ListDevices(ctx)
		return lErr
	})
	return devs, mapError(err)
}

func (m *mcpServiceAdapter) ResolveDevice(ctx context.Context, selector string) (*api.Device, error) {
	cfg, creds, client, _, err := m.app.loadConfigAndClient(true)
	if err != nil {
		return nil, err
	}
	return m.app.resolveDevice(ctx, cfg, creds, client, selector)
}

func (m *mcpServiceAdapter) PushFile(ctx context.Context, device *api.Device, localPath, overrideTo string, dryRun bool) (*api.PushResult, error) {
	_, creds, client, _, err := m.app.loadConfigAndClient(true)
	if err != nil {
		return nil, err
	}
	var res *api.PushResult
	err = m.app.withAutoRelogin(ctx, client, creds, func() error {
		var pErr error
		res, pErr = client.PushFile(ctx, device, localPath, overrideTo, dryRun)
		return pErr
	})
	return res, mapError(err)
}

func (m *mcpServiceAdapter) PushURL(ctx context.Context, device *api.Device, targetURL, savePath string, clean, summary bool) (*api.PushResult, error) {
	_, creds, client, _, err := m.app.loadConfigAndClient(true)
	if err != nil {
		return nil, err
	}
	var res *api.PushResult
	err = m.app.withAutoRelogin(ctx, client, creds, func() error {
		var pErr error
		res, pErr = client.PushURL(ctx, device, targetURL, savePath, clean, summary)
		return pErr
	})
	return res, mapError(err)
}

func (m *mcpServiceAdapter) PushText(ctx context.Context, device *api.Device, text, title, overrideTo string, dryRun bool) (*api.PushResult, error) {
	_, creds, client, _, err := m.app.loadConfigAndClient(true)
	if err != nil {
		return nil, err
	}
	fname := api.BuildTextFilename(title, time.Now())
	var res *api.PushResult
	err = m.app.withAutoRelogin(ctx, client, creds, func() error {
		var pErr error
		res, pErr = client.PushBytes(ctx, api.PushBytesOptions{
			Device:      device,
			Filename:    fname,
			Data:        []byte(text),
			Kind:        "text",
			OverrideTo:  overrideTo,
			DryRun:      dryRun,
			ContentType: "text/plain",
			Prefix:      "uploads/book",
		})
		return pErr
	})
	return res, mapError(err)
}

func (m *mcpServiceAdapter) ListTasks(ctx context.Context, device *api.Device, status, taskType string, page, pageSize int) (*api.TaskListResponse, error) {
	_, creds, client, _, err := m.app.loadConfigAndClient(true)
	if err != nil {
		return nil, err
	}
	var resp *api.TaskListResponse
	err = m.app.withAutoRelogin(ctx, client, creds, func() error {
		var lErr error
		resp, lErr = client.ListTasks(ctx, api.TaskListOptions{
			Device:   device,
			Status:   status,
			TaskType: taskType,
			Page:     page,
			PageSize: pageSize,
		})
		return lErr
	})
	return resp, mapError(err)
}

func (m *mcpServiceAdapter) CancelTask(ctx context.Context, taskID string, device *api.Device) error {
	_, creds, client, _, err := m.app.loadConfigAndClient(true)
	if err != nil {
		return err
	}
	err = m.app.withAutoRelogin(ctx, client, creds, func() error {
		return client.DeleteTask(ctx, taskID, device)
	})
	return mapError(err)
}

func (m *mcpServiceAdapter) ListBooks(ctx context.Context, search string, finishedOnly bool) (*api.ReadingBooksResponse, error) {
	_, creds, client, _, err := m.app.loadConfigAndClient(true)
	if err != nil {
		return nil, err
	}
	var resp *api.ReadingBooksResponse
	if err := m.app.withAutoRelogin(ctx, client, creds, func() error {
		var lErr error
		resp, lErr = client.ListAllReadingBooks(ctx)
		return lErr
	}); err != nil {
		return nil, mapError(err)
	}
	q := strings.ToLower(strings.TrimSpace(search))
	if q != "" || finishedOnly {
		filtered := make([]api.ReadingBook, 0, len(resp.Books))
		for _, b := range resp.Books {
			if finishedOnly && !b.IsFinished {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(b.BookName), q) {
				continue
			}
			filtered = append(filtered, b)
		}
		resp.Books = filtered
	}
	return resp, nil
}

func (m *mcpServiceAdapter) GetBookmarks(ctx context.Context, bookQuery string, includeEmpty bool) (string, []api.Bookmark, error) {
	_, creds, client, _, err := m.app.loadConfigAndClient(true)
	if err != nil {
		return "", nil, err
	}
	var bmBooks *api.BookmarkBooksResponse
	if err := m.app.withAutoRelogin(ctx, client, creds, func() error {
		var lErr error
		bmBooks, lErr = client.ListAllBookmarkBooks(ctx)
		return lErr
	}); err != nil {
		return "", nil, mapError(err)
	}
	bookName := strings.TrimSpace(bookQuery)
	if bookName == "" {
		return "", nil, fmt.Errorf("book parameter is required (books with bookmarks: %d)", len(bmBooks.Books))
	}
	if matched := findBookByQuery(bmBooks.Books, bookName); matched != nil {
		bookName = matched.BookName
	}
	items, err := client.GetAllBookBookmarks(ctx, bookName, includeEmpty)
	return bookName, items, mapError(err)
}

func (m *mcpServiceAdapter) ExportReading(ctx context.Context, bookFilter string, bookmarksOnly, includeEmpty bool) (*export.LibraryExport, error) {
	cfg, creds, client, _, err := m.app.loadConfigAndClient(true)
	if err != nil {
		return nil, err
	}
	return collectLibraryExport(ctx, m.app, cfg.Nickname, creds, client, bookFilter, bookmarksOnly, includeEmpty)
}

func (m *mcpServiceAdapter) PrepWallpaper(ctx context.Context, inputPath, outPath string, opts wallpaper.Options, send bool, device *api.Device, saveTo string) (map[string]any, error) {
	res, err := wallpaper.PrepareFile(inputPath, opts)
	if err != nil {
		return nil, err
	}
	writtenPath := strings.TrimSpace(outPath)
	if writtenPath == "" && !send {
		base := strings.TrimSuffix(filepath.Base(inputPath), filepath.Ext(inputPath))
		writtenPath = filepath.Join(filepath.Dir(inputPath), fmt.Sprintf("%s_%dx%d.%s", base, res.Width, res.Height, res.Format))
	}
	if writtenPath != "" {
		if dir := filepath.Dir(writtenPath); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, err
			}
		}
		if err := os.WriteFile(writtenPath, res.Data, 0o644); err != nil {
			return nil, err
		}
	}
	var pushRes *api.PushResult
	if send && device != nil {
		_, creds, client, _, err := m.app.loadConfigAndClient(true)
		if err != nil {
			return nil, err
		}
		pushName := writtenPath
		if pushName == "" {
			base := strings.TrimSuffix(filepath.Base(inputPath), filepath.Ext(inputPath))
			pushName = fmt.Sprintf("%s_%dx%d.%s", base, res.Width, res.Height, res.Format)
		}
		if err := m.app.withAutoRelogin(ctx, client, creds, func() error {
			var pErr error
			pushRes, pErr = client.PushBytes(ctx, api.PushBytesOptions{
				Device:     device,
				Filename:   filepath.Base(pushName),
				Data:       res.Data,
				Kind:       "file",
				OverrideTo: saveTo,
			})
			return pErr
		}); err != nil {
			return nil, mapError(err)
		}
	}
	return map[string]any{
		"output": writtenPath,
		"format": res.Format,
		"width":  res.Width,
		"height": res.Height,
		"bytes":  len(res.Data),
		"push":   pushRes,
	}, nil
}
