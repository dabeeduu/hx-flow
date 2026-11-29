package flow_test

import (
	"errors"
	"testing"

	"github.com/dabeeduu/hx-flow/internal/flow"
)

func indexedFunc(id, file string, start, end int, calls ...flow.CallSite) flow.IndexedFunc {
	return flow.IndexedFunc{
		Symbol: flow.Symbol{ID: id, Name: id, File: file, StartLine: start, EndLine: end},
		Calls:  calls,
	}
}

func callTo(file string, line int, targetIDs ...string) flow.CallSite {
	site := flow.CallSite{File: file, Line: line, ResolutionStatus: flow.Resolved, DispatchKind: flow.DispatchStatic}
	for _, id := range targetIDs {
		site.Targets = append(site.Targets, flow.Symbol{ID: id, Name: id})
	}
	return site
}

func newTestIndex() *flow.Index {
	return flow.NewIndex("fp-1", []flow.IndexedFunc{
		indexedFunc("handler", "/src/a.go", 10, 20, callTo("/src/a.go", 12, "usecase"), callTo("/src/a.go", 15, "usecase")),
		indexedFunc("usecase", "/src/a.go", 30, 40, callTo("/src/a.go", 35, "repo")),
		indexedFunc("repo", "/src/b.go", 5, 9),
		indexedFunc("route", "/src/b.go", 20, 25, callTo("/src/b.go", 22, "handler", "usecase")),
	}, []string{"package x: broken"})
}

func TestIndex_EnclosingFunc(t *testing.T) {
	tests := []struct {
		name     string
		file     string
		line     int
		wantID   string
		wantFail bool
	}{
		{"success - first line", "/src/a.go", 10, "handler", false},
		{"success - last line", "/src/a.go", 20, "handler", false},
		{"success - other file same line range", "/src/b.go", 6, "repo", false},
		{"error - between functions", "/src/a.go", 25, "", true},
		{"error - unknown file", "/src/zzz.go", 12, "", true},
	}
	ix := newTestIndex()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ix.EnclosingFunc(tc.file, tc.line)
			if (err != nil) != tc.wantFail {
				t.Fatalf("err = %v, wantFail %v", err, tc.wantFail)
			}
			if got.ID != tc.wantID {
				t.Errorf("ID = %q, want %q", got.ID, tc.wantID)
			}
		})
	}
}

func TestIndex_Calls(t *testing.T) {
	ix := newTestIndex()
	tests := []struct {
		name      string
		id        string
		wantCalls int
		wantErr   bool
	}{
		{"success - function with calls", "handler", 2, false},
		{"success - function without calls", "repo", 0, false},
		{"error - function outside the index", "strings.ToUpper", 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls, err := ix.Calls(flow.Symbol{ID: tc.id})
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if len(calls) != tc.wantCalls {
				t.Errorf("got %d calls, want %d", len(calls), tc.wantCalls)
			}
		})
	}
}

func TestIndex_References(t *testing.T) {
	ix := newTestIndex()
	tests := []struct {
		name      string
		id        string
		wantFrom  []string
		wantLines []int
	}{
		{"success - callers sorted by file then line", "usecase", []string{"handler", "handler", "route"}, []int{12, 15, 22}},
		{"success - single caller", "repo", []string{"usecase"}, []int{35}},
		{"success - candidate target also counts as reference", "handler", []string{"route"}, []int{22}},
		{"success - no callers", "route", nil, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			refs, err := ix.References(flow.Symbol{ID: tc.id})
			if err != nil {
				t.Fatal(err)
			}
			if len(refs) != len(tc.wantFrom) {
				t.Fatalf("got %d refs, want %d", len(refs), len(tc.wantFrom))
			}
			for i, r := range refs {
				if r.From.ID != tc.wantFrom[i] || r.Line != tc.wantLines[i] {
					t.Errorf("ref[%d] = %s L%d, want %s L%d", i, r.From.ID, r.Line, tc.wantFrom[i], tc.wantLines[i])
				}
			}
		})
	}
}

func TestIndex_Metadata(t *testing.T) {
	ix := newTestIndex()
	if ix.Fingerprint != "fp-1" || len(ix.Warnings()) != 1 {
		t.Errorf("fingerprint/warnings = %q/%v", ix.Fingerprint, ix.Warnings())
	}
	if _, err := ix.Calls(flow.Symbol{ID: "nope"}); errors.Is(err, flow.ErrNoSource) {
		t.Log("note: Index returns a plain error; Explorer wraps it as ErrNoSource")
	}
}

func TestExplorer_Rebase(t *testing.T) {
	oldSrc := fakeSource{
		calls: map[string][]flow.CallSite{
			"handler": {callAt(10, "usecase"), callAt(20, "log"), callAt(30)},
			"usecase": {callAt(5, "repoA", "repoB")},
			"repoA":   {},
			"repoB":   {},
		},
	}
	tests := []struct {
		name         string
		newCalls     map[string][]flow.CallSite
		wantSelected int
		wantTarget   int
		wantCalls    int
		wantPath     []string
		wantStale    int
	}{
		{
			name: "success - unchanged source keeps the selection",
			newCalls: map[string][]flow.CallSite{
				"handler": {callAt(10, "usecase"), callAt(20, "log"), callAt(30)},
				"usecase": {callAt(5, "repoA", "repoB")},
			},
			wantSelected: 0, wantTarget: 1, wantCalls: 1, wantPath: []string{"handler", "usecase"},
		},
		{
			name: "success - lines shifted by an edit still select the same call",
			newCalls: map[string][]flow.CallSite{
				"handler": {callAt(10, "usecase"), callAt(20, "log"), callAt(30)},
				"usecase": {callAt(2, "repoZ"), callAt(9, "repoA", "repoB")},
			},
			wantSelected: 1, wantTarget: 1, wantCalls: 2, wantPath: []string{"handler", "usecase"},
		},
		{
			name: "boundary - removed call falls back to a clamped index",
			newCalls: map[string][]flow.CallSite{
				"handler": {callAt(10, "usecase")},
				"usecase": {},
			},
			wantSelected: 0, wantTarget: 0, wantCalls: 0, wantPath: []string{"handler", "usecase"},
		},
		{
			name: "success - function missing from the new source stays as is and is counted stale",
			newCalls: map[string][]flow.CallSite{
				"handler": {callAt(10, "usecase")},
			},
			wantSelected: 0, wantTarget: 1, wantCalls: 1, wantPath: []string{"handler", "usecase"}, wantStale: 1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e, err := flow.NewExplorer(oldSrc, sym("handler"))
			if err != nil {
				t.Fatal(err)
			}
			if err := e.Enter(); err != nil {
				t.Fatal(err)
			}
			e.CycleTarget()
			stale := e.Rebase(fakeSource{calls: tc.newCalls})
			if stale != tc.wantStale {
				t.Errorf("stale = %d, want %d", stale, tc.wantStale)
			}
			var path []string
			for _, f := range e.Frames() {
				path = append(path, f.Symbol.ID)
			}
			if len(path) != len(tc.wantPath) || path[len(path)-1] != tc.wantPath[len(tc.wantPath)-1] {
				t.Fatalf("path = %v, want %v", path, tc.wantPath)
			}
			cur := e.Current()
			if cur.Selected != tc.wantSelected || cur.Target != tc.wantTarget || len(cur.Calls) != tc.wantCalls {
				t.Errorf("selected/target/calls = %d/%d/%d, want %d/%d/%d",
					cur.Selected, cur.Target, len(cur.Calls), tc.wantSelected, tc.wantTarget, tc.wantCalls)
			}
		})
	}
}
