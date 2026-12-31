package tui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/ewijaya/xteink-cli/internal/api"
	"github.com/ewijaya/xteink-cli/internal/config"
	"github.com/ewijaya/xteink-cli/internal/export"
)

type tabID int

const (
	tabBooks tabID = iota
	tabSend
	tabTasks
	tabDevices
)

type sendMode int

const (
	sendModeFile sendMode = iota
	sendModeURL
	sendModeText
)

// Backend supplies XT-Cloud operations to the TUI.
type Backend struct {
	Client        *api.Client
	Config        *config.Config
	Region        string
	AccountLabel  string
	ActiveDevice  *api.Device
}

type loadedDataMsg struct {
	devices []api.Device
	books   []api.ReadingBook
	bmMap   map[string]int
	tasks   []api.Task
	err     error
}

type bookmarksLoadedMsg struct {
	bookName  string
	bookmarks []api.Bookmark
	err       error
}

type actionResultMsg struct {
	status string
	err    error
	reload bool
}

// Model is the Bubble Tea application state for `xteink tui`.
type Model struct {
	backend Backend
	tab     tabID
	width   int
	height  int
	loading bool
	status  string
	errMsg  string

	// Data
	devices []api.Device
	books   []api.ReadingBook
	bmCount map[string]int
	tasks   []api.Task

	// Books tab state
	bookCursor   int
	searchActive bool
	searchQuery  string
	bmModalOpen  bool
	bmModalBook  string
	bmModalItems []api.Bookmark

	// Send tab state
	mode       sendMode
	sendInput  string
	sendTitle  string
	focusTitle bool
	sending    bool

	// Tasks tab state
	taskCursor int

	// Devices tab state
	deviceCursor int
}

// Run launches the interactive full-screen TUI.
func Run(b Backend) error {
	m := NewModel(b)
	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err := p.Run()
	return err
}

// NewModel constructs an initial TUI model.
func NewModel(b Backend) Model {
	return Model{
		backend: b,
		tab:     tabBooks,
		loading: true,
		status:  "Loading XT-Cloud workspace...",
		bmCount: map[string]int{},
	}
}

func (m Model) Init() tea.Cmd {
	return m.loadAllCmd()
}

func (m Model) loadAllCmd() tea.Cmd {
	b := m.backend
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		devs, err := b.Client.ListDevices(ctx)
		if err != nil {
			return loadedDataMsg{err: err}
		}

		active := b.ActiveDevice
		if active == nil && len(devs) > 0 {
			for i := range devs {
				if b.Config != nil && devs[i].CanonicalID() == b.Config.DefaultDevice {
					d := devs[i]
					active = &d
					break
				}
			}
			if active == nil {
				d := devs[0]
				active = &d
			}
		}

		booksResp, bErr := b.Client.ListAllReadingBooks(ctx)
		var books []api.ReadingBook
		if bErr == nil && booksResp != nil {
			books = booksResp.Books
		}

		bmMap := map[string]int{}
		if bmResp, bmErr := b.Client.ListAllBookmarkBooks(ctx); bmErr == nil && bmResp != nil {
			for _, bk := range bmResp.Books {
				bmMap[bk.BookName] = bk.BookmarkCount
			}
		}

		var tasks []api.Task
		if active != nil {
			if tl, tErr := b.Client.ListTasks(ctx, api.TaskListOptions{Device: active, Page: 1, PageSize: 30}); tErr == nil && tl != nil {
				tasks = tl.Tasks
			}
		}

		return loadedDataMsg{
			devices: devs,
			books:   books,
			bmMap:   bmMap,
			tasks:   tasks,
		}
	}
}

func (m Model) loadBookmarksCmd(bookName string) tea.Cmd {
	client := m.backend.Client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		items, err := client.GetAllBookBookmarks(ctx, bookName, false)
		return bookmarksLoadedMsg{bookName: bookName, bookmarks: items, err: err}
	}
}

func (m Model) sendCmd() tea.Cmd {
	client := m.backend.Client
	dev := m.activeDevice()
	mode := m.mode
	input := strings.TrimSpace(m.sendInput)
	title := strings.TrimSpace(m.sendTitle)

	return func() tea.Msg {
		if dev == nil {
			return actionResultMsg{err: fmt.Errorf("no bound device available")}
		}
		if input == "" {
			return actionResultMsg{err: fmt.Errorf("input cannot be empty")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		switch mode {
		case sendModeFile:
			res, err := client.PushFile(ctx, dev, input, "", false)
			if err != nil {
				return actionResultMsg{err: err}
			}
			return actionResultMsg{
				status: fmt.Sprintf("Queued file %s -> %s (task %s)", res.Filename, dev.DisplayName(), res.TaskID),
				reload: true,
			}
		case sendModeURL:
			res, err := client.PushURL(ctx, dev, input, "", true, false)
			if err != nil {
				return actionResultMsg{err: err}
			}
			return actionResultMsg{
				status: fmt.Sprintf("Queued URL -> %s (task %s)", dev.DisplayName(), res.TaskID),
				reload: true,
			}
		default:
			fname := api.BuildTextFilename(title, time.Now())
			res, err := client.PushBytes(ctx, api.PushBytesOptions{
				Device:      dev,
				Filename:    fname,
				Data:        []byte(input),
				Kind:        "text",
				ContentType: "text/plain",
				Prefix:      "uploads/book",
			})
			if err != nil {
				return actionResultMsg{err: err}
			}
			return actionResultMsg{
				status: fmt.Sprintf("Queued note %s -> %s (task %s)", res.Filename, dev.DisplayName(), res.TaskID),
				reload: true,
			}
		}
	}
}

func (m Model) cancelTaskCmd(taskID string) tea.Cmd {
	client := m.backend.Client
	dev := m.activeDevice()
	return func() tea.Msg {
		if dev == nil {
			return actionResultMsg{err: fmt.Errorf("no active device")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := client.DeleteTask(ctx, taskID, dev); err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{status: "Cancelled task " + taskID, reload: true}
	}
}

func (m Model) exportBookCmd(book api.ReadingBook) tea.Cmd {
	client := m.backend.Client
	account := m.backend.AccountLabel
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		bms, _ := client.GetAllBookBookmarks(ctx, book.BookName, false)
		lib := export.BuildLibraryExport(account, []api.ReadingBook{book}, map[string][]api.Bookmark{book.BookName: bms}, time.Now())
		md := export.RenderBookMarkdown(lib.Books[0], lib.ExportedAt)
		outName := api.SanitizeFilename(export.CleanBookTitle(book.BookName)) + ".md"
		if err := os.WriteFile(outName, []byte(md), 0o644); err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{status: fmt.Sprintf("Exported %q (%d bookmarks) -> ./%s", export.CleanBookTitle(book.BookName), len(bms), outName)}
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case loadedDataMsg:
		m.loading = false
		if msg.err != nil {
			m.errMsg = msg.err.Error()
			m.status = "Failed to load data"
			return m, nil
		}
		m.errMsg = ""
		m.devices = msg.devices
		m.books = msg.books
		m.bmCount = msg.bmMap
		m.tasks = msg.tasks
		if m.backend.ActiveDevice == nil && len(m.devices) > 0 {
			for i := range m.devices {
				if m.backend.Config != nil && m.devices[i].CanonicalID() == m.backend.Config.DefaultDevice {
					d := m.devices[i]
					m.backend.ActiveDevice = &d
					break
				}
			}
			if m.backend.ActiveDevice == nil {
				d := m.devices[0]
				m.backend.ActiveDevice = &d
			}
		}
		m.status = fmt.Sprintf("Loaded %d books, %d tasks, %d device(s)", len(m.books), len(m.tasks), len(m.devices))
		return m, nil

	case bookmarksLoadedMsg:
		if msg.err != nil {
			m.errMsg = msg.err.Error()
			return m, nil
		}
		m.errMsg = ""
		m.bmModalOpen = true
		m.bmModalBook = msg.bookName
		m.bmModalItems = msg.bookmarks
		return m, nil

	case actionResultMsg:
		m.sending = false
		if msg.err != nil {
			m.errMsg = msg.err.Error()
			return m, nil
		}
		m.errMsg = ""
		m.status = msg.status
		if m.tab == tabSend {
			m.sendInput = ""
			m.sendTitle = ""
		}
		if msg.reload {
			m.loading = true
			return m, m.loadAllCmd()
		}
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	if key == "ctrl+c" {
		return m, tea.Quit
	}

	// Modal dismissal on Books tab.
	if m.bmModalOpen {
		if key == "esc" || key == "enter" || key == "q" {
			m.bmModalOpen = false
			return m, nil
		}
		return m, nil
	}

	// Search typing mode on Books tab.
	if m.tab == tabBooks && m.searchActive {
		switch key {
		case "esc":
			m.searchActive = false
			m.searchQuery = ""
			m.bookCursor = 0
		case "enter":
			m.searchActive = false
			m.bookCursor = 0
		case "backspace":
			if len(m.searchQuery) > 0 {
				r := []rune(m.searchQuery)
				m.searchQuery = string(r[:len(r)-1])
				m.bookCursor = 0
			}
		default:
			if len(msg.Runes) > 0 {
				m.searchQuery += string(msg.Runes)
				m.bookCursor = 0
			}
		}
		return m, nil
	}

	// Send tab text entry.
	if m.tab == tabSend {
		switch key {
		case "esc":
			m.tab = tabBooks
			return m, nil
		case "tab":
			if m.mode == sendModeText {
				m.focusTitle = !m.focusTitle
				return m, nil
			}
			m.tab = (m.tab + 1) % 4
			return m, nil
		case "ctrl+t":
			m.mode = (m.mode + 1) % 3
			m.focusTitle = false
			return m, nil
		case "ctrl+u":
			if m.focusTitle {
				m.sendTitle = ""
			} else {
				m.sendInput = ""
			}
			return m, nil
		case "ctrl+s", "enter":
			if m.sending {
				return m, nil
			}
			if key == "enter" && m.focusTitle {
				m.focusTitle = false
				return m, nil
			}
			m.sending = true
			m.status = "Sending to XT-Cloud..."
			return m, m.sendCmd()
		case "backspace":
			if m.focusTitle {
				if len(m.sendTitle) > 0 {
					r := []rune(m.sendTitle)
					m.sendTitle = string(r[:len(r)-1])
				}
			} else if len(m.sendInput) > 0 {
				r := []rune(m.sendInput)
				m.sendInput = string(r[:len(r)-1])
			}
			return m, nil
		default:
			if len(msg.Runes) > 0 {
				if m.focusTitle {
					m.sendTitle += string(msg.Runes)
				} else {
					m.sendInput += string(msg.Runes)
				}
				return m, nil
			}
		}
	}

	// Global navigation keys (outside text-entry modes).
	switch key {
	case "q":
		return m, tea.Quit
	case "1":
		m.tab = tabBooks
		return m, nil
	case "2":
		m.tab = tabSend
		return m, nil
	case "3":
		m.tab = tabTasks
		return m, nil
	case "4":
		m.tab = tabDevices
		return m, nil
	case "tab":
		m.tab = (m.tab + 1) % 4
		return m, nil
	case "shift+tab":
		m.tab = (m.tab + 3) % 4
		return m, nil
	case "r":
		m.loading = true
		m.status = "Refreshing..."
		return m, m.loadAllCmd()
	}

	// Per-tab controls.
	switch m.tab {
	case tabBooks:
		filtered := m.filteredBooks()
		switch key {
		case "j", "down":
			if m.bookCursor < len(filtered)-1 {
				m.bookCursor++
			}
		case "k", "up":
			if m.bookCursor > 0 {
				m.bookCursor--
			}
		case "/":
			m.searchActive = true
		case "enter":
			if len(filtered) > 0 && m.bookCursor < len(filtered) {
				bk := filtered[m.bookCursor]
				m.status = "Loading bookmarks for " + export.CleanBookTitle(bk.BookName) + "..."
				return m, m.loadBookmarksCmd(bk.BookName)
			}
		case "e":
			if len(filtered) > 0 && m.bookCursor < len(filtered) {
				bk := filtered[m.bookCursor]
				m.status = "Exporting Markdown..."
				return m, m.exportBookCmd(bk)
			}
		}

	case tabTasks:
		switch key {
		case "j", "down":
			if m.taskCursor < len(m.tasks)-1 {
				m.taskCursor++
			}
		case "k", "up":
			if m.taskCursor > 0 {
				m.taskCursor--
			}
		case "x", "d":
			if len(m.tasks) > 0 && m.taskCursor < len(m.tasks) {
				t := m.tasks[m.taskCursor]
				m.status = "Cancelling task " + t.EffectiveID() + "..."
				return m, m.cancelTaskCmd(t.EffectiveID())
			}
		}

	case tabDevices:
		switch key {
		case "j", "down":
			if m.deviceCursor < len(m.devices)-1 {
				m.deviceCursor++
			}
		case "k", "up":
			if m.deviceCursor > 0 {
				m.deviceCursor--
			}
		case "enter":
			if len(m.devices) > 0 && m.deviceCursor < len(m.devices) {
				d := m.devices[m.deviceCursor]
				m.backend.ActiveDevice = &d
				if m.backend.Config != nil {
					m.backend.Config.DefaultDevice = d.CanonicalID()
					_ = m.backend.Config.Save()
				}
				m.status = fmt.Sprintf("Active device set to %s (%s)", d.DisplayName(), d.CanonicalID())
				m.loading = true
				return m, m.loadAllCmd()
			}
		}
	}

	return m, nil
}

func (m Model) View() string {
	w := m.width
	if w <= 0 {
		w = 100
	}

	headerStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15")).Background(lipgloss.Color("236")).Padding(0, 1)
	activeTabStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color("15")).Padding(0, 1)
	inactiveTabStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("248")).Padding(0, 1)
	mutedStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	errStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Bold(true)
	okStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	boxStyle := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("240")).Padding(0, 1).Width(maxInt(40, w-4))

	devLabel := "no device"
	if d := m.activeDevice(); d != nil {
		devLabel = fmt.Sprintf("%s (%dx%d)", d.DisplayName(), d.ScreenWidth, d.ScreenHeight)
	}
	header := headerStyle.Width(w).Render(
		fmt.Sprintf("XTEINK XT-Cloud (%s)  |  %s  |  %s", m.backend.Region, m.backend.AccountLabel, devLabel),
	)

	tabNames := []string{"1 Books", "2 Send", "3 Tasks", "4 Devices"}
	var tabs []string
	for i, name := range tabNames {
		if tabID(i) == m.tab {
			tabs = append(tabs, activeTabStyle.Render(name))
		} else {
			tabs = append(tabs, inactiveTabStyle.Render(name))
		}
	}
	tabBar := strings.Join(tabs, " ")

	var body string
	switch {
	case m.bmModalOpen:
		body = m.renderBookmarksModal(boxStyle, mutedStyle)
	case m.tab == tabBooks:
		body = m.renderBooksTab(boxStyle, mutedStyle)
	case m.tab == tabSend:
		body = m.renderSendTab(boxStyle, mutedStyle)
	case m.tab == tabTasks:
		body = m.renderTasksTab(boxStyle, mutedStyle)
	case m.tab == tabDevices:
		body = m.renderDevicesTab(boxStyle, mutedStyle)
	}

	statusLine := okStyle.Render(m.status)
	if m.errMsg != "" {
		statusLine = errStyle.Render("Error: " + m.errMsg)
	}

	footer := mutedStyle.Render(m.footerHelp())

	return strings.Join([]string{header, tabBar, body, statusLine, footer}, "\n")
}

func (m Model) renderBooksTab(boxStyle, mutedStyle lipgloss.Style) string {
	var sb strings.Builder
	filtered := m.filteredBooks()
	if m.searchActive || m.searchQuery != "" {
		cursor := ""
		if m.searchActive {
			cursor = "_"
		}
		sb.WriteString(fmt.Sprintf("Filter: %s%s (%d matches)\n\n", m.searchQuery, cursor, len(filtered)))
	}
	if len(filtered) == 0 {
		sb.WriteString(mutedStyle.Render("No books loaded or matching filter."))
		return boxStyle.Render(sb.String())
	}

	maxRows := m.visibleRows()
	start := 0
	if m.bookCursor >= maxRows {
		start = m.bookCursor - maxRows + 1
	}
	end := minInt(len(filtered), start+maxRows)

	for i := start; i < end; i++ {
		bk := filtered[i]
		prefix := "  "
		if i == m.bookCursor {
			prefix = "> "
		}
		bar := progressBar(bk.ProgressPercent, 10)
		bms := m.bmCount[bk.BookName]
		bmBadge := ""
		if bms > 0 {
			bmBadge = fmt.Sprintf(" [%d bm]", bms)
		}
		title := truncateText(export.CleanBookTitle(bk.BookName), maxInt(20, m.width-48))
		line := fmt.Sprintf("%s%s %3d%%  %-7s  %s%s",
			prefix, bar, bk.ProgressPercent, export.FormatDuration(bk.DurationSeconds), title, bmBadge)
		if i == m.bookCursor {
			line = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15")).Render(line)
		}
		sb.WriteString(line + "\n")
	}
	return boxStyle.Render(strings.TrimRight(sb.String(), "\n"))
}

func (m Model) renderBookmarksModal(boxStyle, mutedStyle lipgloss.Style) string {
	var sb strings.Builder
	sb.WriteString(lipgloss.NewStyle().Bold(true).Render("Bookmarks: "+export.CleanBookTitle(m.bmModalBook)) + "\n\n")
	if len(m.bmModalItems) == 0 {
		sb.WriteString(mutedStyle.Render("No text bookmarks saved for this book."))
	} else {
		for i, bm := range m.bmModalItems {
			if i >= 12 {
				sb.WriteString(mutedStyle.Render(fmt.Sprintf("... and %d more (press 'e' on Books tab to export full Markdown)", len(m.bmModalItems)-12)))
				break
			}
			hdr := bm.ChapterTitle
			if hdr == "" && bm.ChapterIndex > 0 {
				hdr = fmt.Sprintf("Chapter %d", bm.ChapterIndex)
			}
			sb.WriteString(fmt.Sprintf("%d. %s\n", i+1, mutedStyle.Render(hdr)))
			sb.WriteString("   " + truncateText(strings.ReplaceAll(bm.Content, "\n", " "), maxInt(30, m.width-12)) + "\n\n")
		}
	}
	return boxStyle.Render(strings.TrimRight(sb.String(), "\n"))
}

func (m Model) renderSendTab(boxStyle, mutedStyle lipgloss.Style) string {
	var sb strings.Builder
	modeNames := []string{"File Path", "Web URL", "Text Note"}
	var pills []string
	for i, name := range modeNames {
		if sendMode(i) == m.mode {
			pills = append(pills, "["+name+"]")
		} else {
			pills = append(pills, " "+name+" ")
		}
	}
	sb.WriteString("Mode (Ctrl+T to cycle): " + strings.Join(pills, "  ") + "\n\n")

	if m.mode == sendModeText {
		tMark := " "
		bMark := ">"
		if m.focusTitle {
			tMark = ">"
			bMark = " "
		}
		sb.WriteString(fmt.Sprintf("%s Title (optional, Tab to switch): %s\n", tMark, m.sendTitle))
		sb.WriteString(fmt.Sprintf("%s Note text: %s_\n", bMark, m.sendInput))
	} else if m.mode == sendModeURL {
		sb.WriteString(fmt.Sprintf("> URL (https://...): %s_\n", m.sendInput))
	} else {
		sb.WriteString(fmt.Sprintf("> Local file path (EPUB/TXT/XTCZ/PNG/XTH/TTF): %s_\n", m.sendInput))
	}

	sb.WriteString("\n" + mutedStyle.Render("Press Enter or Ctrl+S to upload & queue to your active device. Press Esc to return to Books."))
	return boxStyle.Render(sb.String())
}

func (m Model) renderTasksTab(boxStyle, mutedStyle lipgloss.Style) string {
	var sb strings.Builder
	if len(m.tasks) == 0 {
		sb.WriteString(mutedStyle.Render("No cloud tasks found for active device."))
		return boxStyle.Render(sb.String())
	}
	maxRows := m.visibleRows()
	start := 0
	if m.taskCursor >= maxRows {
		start = m.taskCursor - maxRows + 1
	}
	end := minInt(len(m.tasks), start+maxRows)
	for i := start; i < end; i++ {
		t := m.tasks[i]
		prefix := "  "
		if i == m.taskCursor {
			prefix = "> "
		}
		line := fmt.Sprintf("%s%-10s  %-14s  %s  (%s)",
			prefix, t.Status, t.TaskType, truncateText(t.SavePath, maxInt(20, m.width-52)), truncateText(t.EffectiveID(), 14))
		if i == m.taskCursor {
			line = lipgloss.NewStyle().Bold(true).Render(line)
		}
		sb.WriteString(line + "\n")
	}
	return boxStyle.Render(strings.TrimRight(sb.String(), "\n"))
}

func (m Model) renderDevicesTab(boxStyle, mutedStyle lipgloss.Style) string {
	var sb strings.Builder
	if len(m.devices) == 0 {
		sb.WriteString(mutedStyle.Render("No bound devices found."))
		return boxStyle.Render(sb.String())
	}
	activeID := ""
	if d := m.activeDevice(); d != nil {
		activeID = d.CanonicalID()
	}
	for i, d := range m.devices {
		prefix := "  "
		if i == m.deviceCursor {
			prefix = "> "
		}
		mark := " "
		if d.CanonicalID() == activeID {
			mark = "*"
		}
		line := fmt.Sprintf("%s[%s] %-16s  %-26s  %dx%d  %s",
			prefix, mark, d.DisplayName(), d.CanonicalID(), d.ScreenWidth, d.ScreenHeight, d.Version)
		if i == m.deviceCursor {
			line = lipgloss.NewStyle().Bold(true).Render(line)
		}
		sb.WriteString(line + "\n")
	}
	return boxStyle.Render(strings.TrimRight(sb.String(), "\n"))
}

func (m Model) footerHelp() string {
	if m.bmModalOpen {
		return "Esc/Enter: close bookmarks"
	}
	switch m.tab {
	case tabBooks:
		if m.searchActive {
			return "Type to filter · Enter: apply · Esc: clear"
		}
		return "1-4/Tab: switch view · j/k: move · /: filter · Enter: bookmarks · e: export .md · r: refresh · q: quit"
	case tabSend:
		return "Ctrl+T: switch File/URL/Text · Enter/Ctrl+S: send · Ctrl+U: clear · Esc: back to Books"
	case tabTasks:
		return "1-4/Tab: switch view · j/k: move · x: cancel task · r: refresh · q: quit"
	case tabDevices:
		return "1-4/Tab: switch view · j/k: move · Enter: set default device · r: refresh · q: quit"
	default:
		return "q: quit"
	}
}

func (m Model) filteredBooks() []api.ReadingBook {
	q := strings.ToLower(strings.TrimSpace(m.searchQuery))
	if q == "" {
		return m.books
	}
	var out []api.ReadingBook
	for _, b := range m.books {
		if strings.Contains(strings.ToLower(b.BookName), q) {
			out = append(out, b)
		}
	}
	return out
}

func (m Model) activeDevice() *api.Device {
	if m.backend.ActiveDevice != nil {
		return m.backend.ActiveDevice
	}
	if len(m.devices) > 0 {
		d := m.devices[0]
		return &d
	}
	return nil
}

func (m Model) visibleRows() int {
	if m.height <= 12 {
		return 10
	}
	return m.height - 9
}

func progressBar(pct, width int) string {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	filled := (pct * width) / 100
	return "[" + strings.Repeat("█", filled) + strings.Repeat("░", width-filled) + "]"
}

func truncateText(s string, max int) string {
	r := []rune(s)
	if len(r) <= max || max < 4 {
		return s
	}
	return string(r[:max-1]) + "…"
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
