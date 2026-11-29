package tui_test

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dabeeduu/hx-flow/internal/analyzer/golang"
	"github.com/dabeeduu/hx-flow/internal/flow"
	"github.com/dabeeduu/hx-flow/internal/tui"
)

func key(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func TestModel_Keys(t *testing.T) {
	tests := []struct {
		name         string
		keys         []string
		wantContains []string
	}{
		{"success - starts on the enclosing method", nil, []string{"(*Usecase).Create", "helper(name)"}},
		{"success - enter descends into helper", []string{"enter"}, []string{"(*Usecase).Create → helper", "strings.ToUpper(s)"}},
		{"success - back returns to the caller", []string{"enter", "b"}, []string{"u.repo.Create(name)"}},
		{"success - select interface call shows candidates", []string{"j"}, []string{"targets (interface)", "(memRepo).Create"}},
		{"error - enter on stdlib callee reports no source", []string{"enter", "enter"}, []string{"no source available"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a, err := golang.Load("../../testdata/basic")
			if err != nil {
				t.Fatal(err)
			}
			sym, err := a.EnclosingFunc("../../testdata/basic/basic.go", 12)
			if err != nil {
				t.Fatal(err)
			}
			ex, err := flow.NewExplorer(a, sym)
			if err != nil {
				t.Fatal(err)
			}
			var m tea.Model = tui.New(ex, "/nonexistent-root")
			for _, k := range tc.keys {
				m, _ = m.Update(key(k))
			}
			view := m.View()
			for _, want := range tc.wantContains {
				if !strings.Contains(view, want) {
					t.Errorf("view missing %q:\n%s", want, view)
				}
			}
		})
	}
}

func TestModel_Up(t *testing.T) {
	tests := []struct {
		name         string
		startLine    int
		keys         []string
		wantContains []string
	}{
		{"success - u with several callers opens the picker", 17, []string{"u"}, []string{"callers of", "(*Usecase).Create", "caller"}},
		{"success - picking the first caller puts it before the function", 17, []string{"u", "enter"}, []string{"(*Usecase).Create → helper"}},
		{"success - picking the second caller", 17, []string{"u", "j", "enter"}, []string{"caller → helper"}},
		{"success - esc cancels the picker", 17, []string{"u", "esc"}, []string{"strings.ToUpper(s)"}},
		{"success - value reference (route registration) is offered as a caller", 12, []string{"u", "j"}, []string{"register", "value"}},
		{"error - function without callers reports it", 33, []string{"u"}, []string{"no callers found"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a, err := golang.Load("../../testdata/basic")
			if err != nil {
				t.Fatal(err)
			}
			sym, err := a.EnclosingFunc("../../testdata/basic/basic.go", tc.startLine)
			if err != nil {
				t.Fatal(err)
			}
			ex, err := flow.NewExplorer(a, sym)
			if err != nil {
				t.Fatal(err)
			}
			var m tea.Model = tui.New(ex, "/nonexistent-root")
			for _, k := range tc.keys {
				m, _ = m.Update(key(k))
			}
			view := m.View()
			for _, want := range tc.wantContains {
				if !strings.Contains(view, want) {
					t.Errorf("view missing %q:\n%s", want, view)
				}
			}
		})
	}
}

func TestModel_WrapsLongSourceLines(t *testing.T) {
	tests := []struct {
		name         string
		width        int
		wantContains []string
	}{
		{"success - wide pane shows the tail of a long line", 160, []string{`"tail-marker-xyz")`}},
		{"success - narrow pane wraps instead of truncating", 80, []string{`"abcdefghij", 3) +`, `"klmnopqrst", 3) +`, `"tail-marker-xyz")`}},
		{"success - very narrow pane still shows the tail", 60, []string{`"tail-marker-xyz")`}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a, err := golang.Load("../../testdata/basic")
			if err != nil {
				t.Fatal(err)
			}
			sym, err := a.EnclosingFunc("../../testdata/basic/basic.go", 37)
			if err != nil {
				t.Fatal(err)
			}
			ex, err := flow.NewExplorer(a, sym)
			if err != nil {
				t.Fatal(err)
			}
			var m tea.Model = tui.New(ex, "/nonexistent-root")
			m, _ = m.Update(tea.WindowSizeMsg{Width: tc.width, Height: 30})
			view := m.View()
			for _, want := range tc.wantContains {
				if !strings.Contains(view, want) {
					t.Errorf("view missing %q:\n%s", want, view)
				}
			}
		})
	}
}

func TestModel_ChoosesLocation(t *testing.T) {
	tests := []struct {
		name       string
		startLine  int
		keys       []string
		wantLine   int
		wantChosen bool
		wantStatus string
	}{
		{"success - o chooses the highlighted call line", 12, []string{"o"}, 12, true, ""},
		{"success - o after moving chooses the new call line", 12, []string{"j", "o"}, 13, true, ""},
		{"success - o in a callee frame chooses that frame's line", 12, []string{"enter", "o"}, 17, true, ""},
		{"success - O chooses the definition of the selected target", 12, []string{"O"}, 16, true, ""},
		{"error - O on an unresolved call chooses nothing", 25, []string{"O"}, 0, false, "no target"},
		{"success - picker keys do not choose", 17, []string{"u", "o"}, 0, false, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a, err := golang.Load("../../testdata/basic")
			if err != nil {
				t.Fatal(err)
			}
			sym, err := a.EnclosingFunc("../../testdata/basic/basic.go", tc.startLine)
			if err != nil {
				t.Fatal(err)
			}
			ex, err := flow.NewExplorer(a, sym)
			if err != nil {
				t.Fatal(err)
			}
			var m tea.Model = tui.New(ex, "/nonexistent-root")
			var cmd tea.Cmd
			for _, k := range tc.keys {
				m, cmd = m.Update(key(k))
			}
			loc, ok := m.(tui.Model).Chosen()
			if ok != tc.wantChosen {
				t.Fatalf("chosen = %v, want %v", ok, tc.wantChosen)
			}
			if ok {
				if !strings.HasSuffix(loc.File, "testdata/basic/basic.go") || loc.Line != tc.wantLine {
					t.Errorf("location = %+v, want basic.go:%d", loc, tc.wantLine)
				}
				if cmd == nil {
					t.Error("choosing should quit the program")
				}
			}
			if tc.wantStatus != "" && !strings.Contains(m.View(), tc.wantStatus) {
				t.Errorf("view missing status %q:\n%s", tc.wantStatus, m.View())
			}
		})
	}
}

func newBasicModel(t *testing.T, opts ...tui.Option) (tea.Model, flow.Symbol) {
	t.Helper()
	a, err := golang.Load("../../testdata/basic")
	if err != nil {
		t.Fatal(err)
	}
	sym, err := a.EnclosingFunc("../../testdata/basic/basic.go", 12)
	if err != nil {
		t.Fatal(err)
	}
	ex, err := flow.NewExplorer(a, sym)
	if err != nil {
		t.Fatal(err)
	}
	return tui.New(ex, "/nonexistent-root", opts...), sym
}

func TestModel_IndexRefresh(t *testing.T) {
	renamed := func(sym flow.Symbol) flow.Source {
		return flow.NewIndex("fp", []flow.IndexedFunc{{
			Symbol: sym,
			Calls: []flow.CallSite{{
				File: sym.File, Line: 12, Expr: "renamed()",
				DispatchKind: flow.DispatchStatic, ResolutionStatus: flow.Resolved,
				Targets: []flow.Symbol{{ID: "x.renamed", Name: "renamed", File: sym.File, StartLine: 40, EndLine: 41}},
			}},
		}}, nil)
	}
	tests := []struct {
		name         string
		opts         []tui.Option
		msg          func(sym flow.Symbol) tea.Msg
		keys         []string
		wantContains []string
		wantMissing  []string
	}{
		{
			name:         "success - stale cache shows a refreshing indicator",
			opts:         []tui.Option{tui.WithOrigin("stale cache", true)},
			wantContains: []string{"stale cache", "refreshing"},
		},
		{
			name:         "success - fresh cache is labelled without refreshing",
			opts:         []tui.Option{tui.WithOrigin("fresh cache", false)},
			wantContains: []string{"fresh cache"},
			wantMissing:  []string{"refreshing"},
		},
		{
			name:         "success - refreshed index replaces the calls and clears the indicator",
			opts:         []tui.Option{tui.WithOrigin("stale cache", true)},
			msg:          func(sym flow.Symbol) tea.Msg { return tui.IndexReadyMsg{Source: renamed(sym)} },
			wantContains: []string{"renamed()", "refreshed"},
			wantMissing:  []string{"refreshing", "L13"},
		},
		{
			name:         "success - refresh while the caller picker is open closes the picker",
			opts:         []tui.Option{tui.WithOrigin("stale cache", true)},
			keys:         []string{"u"},
			msg:          func(sym flow.Symbol) tea.Msg { return tui.IndexReadyMsg{Source: renamed(sym)} },
			wantContains: []string{"renamed()"},
			wantMissing:  []string{"callers of"},
		},
		{
			name:         "error - failed refresh is reported and the old data stays",
			opts:         []tui.Option{tui.WithOrigin("stale cache", true)},
			msg:          func(sym flow.Symbol) tea.Msg { return tui.IndexReadyMsg{Err: errors.New("load boom")} },
			wantContains: []string{"refresh failed", "load boom", "L13"},
			wantMissing:  []string{"refreshing"},
		},
		{
			name: "error - save failure still swaps the index and warns",
			opts: []tui.Option{tui.WithOrigin("no cache", true)},
			msg: func(sym flow.Symbol) tea.Msg {
				return tui.IndexReadyMsg{Source: renamed(sym), Err: errors.New("cache not saved")}
			},
			wantContains: []string{"renamed()", "cache not saved"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, sym := newBasicModel(t, tc.opts...)
			for _, k := range tc.keys {
				m, _ = m.Update(key(k))
			}
			if tc.msg != nil {
				m, _ = m.Update(tc.msg(sym))
			}
			view := m.View()
			for _, want := range tc.wantContains {
				if !strings.Contains(view, want) {
					t.Errorf("view missing %q:\n%s", want, view)
				}
			}
			for _, unwanted := range tc.wantMissing {
				if strings.Contains(view, unwanted) {
					t.Errorf("view should not contain %q:\n%s", unwanted, view)
				}
			}
		})
	}
}
