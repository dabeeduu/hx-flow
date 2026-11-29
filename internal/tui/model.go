package tui

import (
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dabeeduu/hx-flow/internal/flow"
)

var (
	titleStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39"))
	dimStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	selectedStyle = lipgloss.NewStyle().Bold(true).Background(lipgloss.Color("24")).Foreground(lipgloss.Color("255"))
	callLineStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	errorStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	paneStyle     = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("240"))
)

type Model struct {
	explorer   *flow.Explorer
	moduleRoot string
	width      int
	height     int
	status     string
	files      map[string][]string

	chosen *flow.Location

	origin     string
	refreshing bool
	indexNote  string

	callers      []flow.Reference
	pickingUp    bool
	callerCursor int
}

type Option func(*Model)

func WithOrigin(origin string, refreshing bool) Option {
	return func(m *Model) { m.origin, m.refreshing = origin, refreshing }
}

type IndexReadyMsg struct {
	Source flow.Source
	Err    error
}

func New(explorer *flow.Explorer, moduleRoot string, opts ...Option) Model {
	m := Model{explorer: explorer, moduleRoot: moduleRoot, width: 120, height: 30, files: map[string][]string{}}
	for _, opt := range opts {
		opt(&m)
	}
	return m
}

func (m Model) Init() tea.Cmd { return nil }

func (m Model) Chosen() (flow.Location, bool) {
	if m.chosen == nil {
		return flow.Location{}, false
	}
	return *m.chosen, true
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case IndexReadyMsg:
		m.applyIndex(msg)
	case tea.KeyMsg:
		m.status = ""
		if m.pickingUp {
			return m.updatePicker(msg), nil
		}
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "j", "down":
			m.explorer.Move(1)
		case "k", "up":
			m.explorer.Move(-1)
		case "tab":
			m.explorer.CycleTarget()
		case "enter", "l", "right":
			if err := m.explorer.Enter(); err != nil {
				m.status = err.Error()
			}
		case "b", "h", "left", "esc":
			m.explorer.Back()
		case "u", "K":
			m.startGoingUp()
		case "o":
			loc := m.explorer.SourceLocation()
			m.chosen = &loc
			return m, tea.Quit
		case "O":
			loc, err := m.explorer.TargetLocation()
			if err != nil {
				m.status = "no target to open: " + err.Error()
				break
			}
			m.chosen = &loc
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *Model) applyIndex(msg IndexReadyMsg) {
	m.refreshing = false
	if msg.Source == nil {
		m.indexNote = "refresh failed: " + msg.Err.Error()
		return
	}
	m.pickingUp = false
	stale := m.explorer.Rebase(msg.Source)
	m.indexNote = "index refreshed"
	if stale > 0 {
		m.indexNote += fmt.Sprintf(" (%d function(s) no longer exist)", stale)
	}
	if msg.Err != nil {
		m.indexNote += "; " + msg.Err.Error()
	}
}

func (m *Model) startGoingUp() {
	callers, err := m.explorer.Callers()
	switch {
	case err != nil:
		m.status = err.Error()
	case len(callers) == 0:
		m.status = "no callers found"
	case len(callers) == 1:
		m.goUp(callers[0])
	default:
		m.callers, m.callerCursor, m.pickingUp = callers, 0, true
	}
}

func (m *Model) goUp(ref flow.Reference) {
	if err := m.explorer.Up(ref); err != nil {
		m.status = err.Error()
	}
}

func (m Model) updatePicker(msg tea.KeyMsg) Model {
	switch msg.String() {
	case "j", "down":
		if m.callerCursor < len(m.callers)-1 {
			m.callerCursor++
		}
	case "k", "up":
		if m.callerCursor > 0 {
			m.callerCursor--
		}
	case "enter", "l", "right":
		m.pickingUp = false
		m.goUp(m.callers[m.callerCursor])
	case "esc", "q", "b", "h", "left":
		m.pickingUp = false
	}
	return m
}

func (m Model) View() string {
	frame := m.explorer.Current()
	bodyHeight := m.height - 4
	if bodyHeight < 5 {
		bodyHeight = 5
	}
	sourceWidth := m.width * 6 / 10
	callsWidth := m.width - sourceWidth

	rightPane := m.renderCalls(frame, callsWidth-2, bodyHeight-2)
	if m.pickingUp {
		rightPane = m.renderCallers(callsWidth-2, bodyHeight-2)
	}
	panes := lipgloss.JoinHorizontal(lipgloss.Top,
		paneStyle.Render(m.renderSource(frame, sourceWidth-2, bodyHeight-2)),
		paneStyle.Render(rightPane),
	)
	help := dimStyle.Render("j/k select  enter into  u callers  b back  tab target  o open here  O open target  q quit")
	if m.pickingUp {
		help = dimStyle.Render("j/k choose caller  enter go up  esc cancel")
	}
	if m.status != "" {
		help = errorStyle.Render(m.status)
	}
	return strings.Join([]string{m.renderBreadcrumb(), panes, help}, "\n")
}

func (m Model) renderBreadcrumb() string {
	var names []string
	for i, f := range m.explorer.Frames() {
		if i == m.explorer.Cursor() {
			names = append(names, titleStyle.Render(f.Symbol.Name))
			continue
		}
		names = append(names, dimStyle.Render(f.Symbol.Name))
	}
	crumb := strings.Join(names, dimStyle.Render(" → "))
	if note := m.indexIndicator(); note != "" {
		crumb += "   " + dimStyle.Render(note)
	}
	return lipgloss.NewStyle().MaxWidth(m.width).Render(crumb)
}

func (m Model) indexIndicator() string {
	switch {
	case m.indexNote != "":
		return m.indexNote
	case m.refreshing:
		return "⟳ " + m.origin + ", refreshing…"
	case m.origin != "":
		return "● " + m.origin
	}
	return ""
}

func (m Model) renderCallers(width, height int) string {
	out := []string{titleStyle.Render("callers of " + m.explorer.Current().Symbol.Name)}
	var rows []string
	for i, r := range m.callers {
		marker := map[flow.ResolutionStatus]string{flow.Resolved: " ", flow.Candidates: "?", flow.Unresolved: "!"}[r.Status]
		line := fmt.Sprintf("%s %s [%s] %s:%d", marker, r.From.Name, r.Kind, shortPath(r.File, m.moduleRoot), r.Line)
		style := lipgloss.NewStyle().MaxWidth(width)
		if i == m.callerCursor {
			style = selectedStyle.MaxWidth(width)
		}
		rows = append(rows, style.Render(line))
	}
	return strings.Join(append(out, windowLines(rows, m.callerCursor, height-1)...), "\n")
}

const gutterWidth = 6

type sourceRow struct {
	lineNo     int
	text       string
	isFirst    bool
	isCall     bool
	isSelected bool
}

func (m Model) renderSource(frame *flow.Frame, width, height int) string {
	sym := frame.Symbol
	lines := m.readLines(sym.File)
	callLines := map[int]bool{}
	for _, c := range frame.Calls {
		callLines[c.Line] = true
	}
	selectedLine := -1
	if site, ok := frame.SelectedCall(); ok {
		selectedLine = site.Line
	}

	var rows []sourceRow
	selectedRow := 0
	for n := sym.StartLine; n <= sym.EndLine; n++ {
		if n == selectedLine {
			selectedRow = len(rows)
		}
		for i, text := range wrapLine(lineText(lines, n), width-gutterWidth) {
			rows = append(rows, sourceRow{n, text, i == 0, callLines[n], n == selectedLine})
		}
	}

	visible := height - 1
	start := rowWindowStart(len(rows), selectedRow, visible)
	header := fmt.Sprintf("%s:%d-%d", shortPath(sym.File, m.moduleRoot), sym.StartLine, sym.EndLine)
	out := []string{dimStyle.MaxWidth(width).Render(header)}
	for _, row := range rows[start:minInt(len(rows), start+visible)] {
		out = append(out, renderSourceRow(row, width))
	}
	return strings.Join(out, "\n")
}

func rowWindowStart(total, focus, visible int) int {
	start := focus - visible/3
	if start > total-visible {
		start = total - visible
	}
	if start < 0 {
		start = 0
	}
	return start
}

func renderSourceRow(row sourceRow, width int) string {
	gutter := strings.Repeat(" ", gutterWidth)
	if row.isFirst {
		gutter = fmt.Sprintf("%4d  ", row.lineNo)
	}
	line := gutter + row.text
	style := lipgloss.NewStyle().MaxWidth(width)
	switch {
	case row.isSelected:
		style = selectedStyle.MaxWidth(width)
	case row.isCall:
		style = callLineStyle.MaxWidth(width)
	}
	return style.Render(line)
}

// wrapLine breaks a source line into rows of at most width cells, preferring to
// break after spaces and indenting continuation rows under the line's own indent.
func wrapLine(text string, width int) []string {
	text = strings.ReplaceAll(text, "\t", "    ")
	if width < 10 {
		width = 10
	}
	indent := text[:len(text)-len(strings.TrimLeft(text, " "))]
	continuation := indent + "  "
	if len(continuation) > width/4 {
		continuation = ""
	}

	var rows []string
	rest := []rune(text)
	prefix := ""
	for len([]rune(prefix))+len(rest) > width {
		room := width - len([]rune(prefix))
		cut := breakPoint(rest, room)
		rows = append(rows, prefix+strings.TrimRight(string(rest[:cut]), " "))
		rest = []rune(strings.TrimLeft(string(rest[cut:]), " "))
		prefix = continuation
	}
	return append(rows, prefix+string(rest))
}

func breakPoint(rest []rune, room int) int {
	for i := room; i > room/2; i-- {
		if strings.ContainsRune(" ,(+&|", rest[i-1]) {
			return i
		}
	}
	return room
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (m Model) renderCalls(frame *flow.Frame, width, height int) string {
	if len(frame.Calls) == 0 {
		return dimStyle.Render("no outgoing calls")
	}
	var out []string
	for i, c := range frame.Calls {
		out = append(out, m.renderCall(c, i == frame.Selected, width))
	}
	list := windowLines(out, frame.Selected, height-targetPaneHeight)
	return strings.Join(append(list, "", m.renderTargets(frame, width)), "\n")
}

const targetPaneHeight = 6

func (m Model) renderCall(c flow.CallSite, selected bool, width int) string {
	marker := map[flow.ResolutionStatus]string{flow.Resolved: " ", flow.Candidates: "?", flow.Unresolved: "!"}[c.ResolutionStatus]
	line := fmt.Sprintf("%s L%-4d %s", marker, c.Line, c.Expr)
	style := lipgloss.NewStyle().MaxWidth(width)
	switch {
	case selected:
		style = selectedStyle.MaxWidth(width)
	case m.isExternal(c):
		style = dimStyle.MaxWidth(width)
	}
	return style.Render(line)
}

func (m Model) renderTargets(frame *flow.Frame, width int) string {
	site, ok := frame.SelectedCall()
	if !ok {
		return ""
	}
	if len(site.Targets) == 0 {
		return errorStyle.MaxWidth(width).Render(fmt.Sprintf("unresolved (%s dispatch)", site.DispatchKind))
	}
	out := []string{titleStyle.Render(fmt.Sprintf("targets (%s)", site.DispatchKind))}
	for i, t := range site.Targets {
		prefix := "  "
		if i == frame.Target {
			prefix = "▶ "
		}
		out = append(out, lipgloss.NewStyle().MaxWidth(width).Render(prefix+t.Name))
		out = append(out, dimStyle.MaxWidth(width).Render("    "+shortPath(t.File, m.moduleRoot)+fmt.Sprintf(":%d", t.StartLine)))
	}
	return strings.Join(out, "\n")
}

func (m Model) isExternal(c flow.CallSite) bool {
	if len(c.Targets) == 0 {
		return false
	}
	return !strings.HasPrefix(c.Targets[0].File, m.moduleRoot)
}

func windowLines(lines []string, focus, height int) []string {
	if height < 1 || len(lines) <= height {
		return lines
	}
	start := focus - height/2
	if start < 0 {
		start = 0
	}
	if start > len(lines)-height {
		start = len(lines) - height
	}
	return lines[start : start+height]
}

func (m Model) readLines(file string) []string {
	if lines, ok := m.files[file]; ok {
		return lines
	}
	data, err := os.ReadFile(file)
	if err != nil {
		m.files[file] = nil
		return nil
	}
	lines := strings.Split(string(data), "\n")
	m.files[file] = lines
	return lines
}

func lineText(lines []string, n int) string {
	if n < 1 || n > len(lines) {
		return ""
	}
	return lines[n-1]
}

func shortPath(file, root string) string {
	if strings.HasPrefix(file, root+"/") {
		return strings.TrimPrefix(file, root+"/")
	}
	return file
}
