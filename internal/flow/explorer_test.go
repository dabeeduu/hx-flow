package flow_test

import (
	"errors"
	"testing"

	"github.com/dabeeduu/hx-flow/internal/flow"
)

type fakeSource struct {
	calls map[string][]flow.CallSite
	refs  map[string][]flow.Reference
}

func (f fakeSource) Calls(sym flow.Symbol) ([]flow.CallSite, error) {
	calls, ok := f.calls[sym.ID]
	if !ok {
		return nil, errors.New("no source")
	}
	return calls, nil
}

func (f fakeSource) References(sym flow.Symbol) ([]flow.Reference, error) {
	return f.refs[sym.ID], nil
}

func sym(id string) flow.Symbol {
	return flow.Symbol{ID: id, Name: id, File: "/src/" + id + ".go", StartLine: 100}
}

func call(targets ...string) flow.CallSite { return callAt(0, targets...) }

func callAt(line int, targets ...string) flow.CallSite {
	site := flow.CallSite{File: "/src/call.go", Line: line, ResolutionStatus: flow.Resolved}
	for _, id := range targets {
		site.Targets = append(site.Targets, sym(id))
	}
	if len(targets) == 0 {
		site.ResolutionStatus = flow.Unresolved
	}
	if len(targets) > 1 {
		site.ResolutionStatus = flow.Candidates
	}
	return site
}

func newSource() fakeSource {
	return fakeSource{
		calls: map[string][]flow.CallSite{
			"handler": {callAt(10, "usecase"), callAt(20, "log"), callAt(30)},
			"usecase": {callAt(5, "repoA", "repoB")},
			"repoA":   {},
			"repoB":   {},
			"service": {callAt(1, "log"), callAt(2, "repoB")},
		},
		refs: map[string][]flow.Reference{
			"usecase": {{From: sym("handler"), Line: 10}},
			"repoA":   {{From: sym("usecase"), Line: 5}, {From: sym("handler"), Line: 10}},
			"repoB":   {{From: sym("service"), Line: 2}},
			"orphan":  {{From: sym("ghost"), Line: 1}},
		},
	}
}

func TestExplorer_Navigation(t *testing.T) {
	tests := []struct {
		name         string
		steps        func(e *flow.Explorer) error
		wantPath     []string
		wantSelected int
		wantTarget   int
		wantErr      error
	}{
		{
			name:     "success - start shows the root function",
			steps:    func(e *flow.Explorer) error { return nil },
			wantPath: []string{"handler"},
		},
		{
			name: "success - move selection down",
			steps: func(e *flow.Explorer) error {
				e.Move(1)
				return nil
			},
			wantPath:     []string{"handler"},
			wantSelected: 1,
		},
		{
			name: "boundary - selection clamps at top",
			steps: func(e *flow.Explorer) error {
				e.Move(-5)
				return nil
			},
			wantPath: []string{"handler"},
		},
		{
			name: "boundary - selection clamps at last call",
			steps: func(e *flow.Explorer) error {
				e.Move(99)
				return nil
			},
			wantPath:     []string{"handler"},
			wantSelected: 2,
		},
		{
			name:     "success - enter descends into the selected callee",
			steps:    func(e *flow.Explorer) error { return e.Enter() },
			wantPath: []string{"handler", "usecase"},
		},
		{
			name: "success - back returns to the caller keeping its selection",
			steps: func(e *flow.Explorer) error {
				e.Move(0)
				if err := e.Enter(); err != nil {
					return err
				}
				e.Back()
				return nil
			},
			wantPath: []string{"handler"},
		},
		{
			name: "success - back at root is a no-op",
			steps: func(e *flow.Explorer) error {
				e.Back()
				return nil
			},
			wantPath: []string{"handler"},
		},
		{
			name: "success - cycle target picks the second candidate before entering",
			steps: func(e *flow.Explorer) error {
				if err := e.Enter(); err != nil {
					return err
				}
				e.CycleTarget()
				return e.Enter()
			},
			wantPath:   []string{"handler", "usecase", "repoB"},
			wantTarget: 0,
		},
		{
			name: "success - cycle target wraps around",
			steps: func(e *flow.Explorer) error {
				if err := e.Enter(); err != nil {
					return err
				}
				e.CycleTarget()
				e.CycleTarget()
				return nil
			},
			wantPath:   []string{"handler", "usecase"},
			wantTarget: 0,
		},
		{
			name: "error - enter on unresolved call keeps state",
			steps: func(e *flow.Explorer) error {
				e.Move(2)
				return e.Enter()
			},
			wantPath:     []string{"handler"},
			wantSelected: 2,
			wantErr:      flow.ErrNoTarget,
		},
		{
			name: "error - enter on callee without source keeps state",
			steps: func(e *flow.Explorer) error {
				e.Move(1)
				return e.Enter()
			},
			wantPath:     []string{"handler"},
			wantSelected: 1,
			wantErr:      flow.ErrNoSource,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e, err := flow.NewExplorer(newSource(), sym("handler"))
			if err != nil {
				t.Fatalf("NewExplorer: %v", err)
			}
			err = tc.steps(e)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			var path []string
			for _, f := range e.Frames() {
				path = append(path, f.Symbol.ID)
			}
			if len(path) != len(tc.wantPath) {
				t.Fatalf("path = %v, want %v", path, tc.wantPath)
			}
			for i := range path {
				if path[i] != tc.wantPath[i] {
					t.Fatalf("path = %v, want %v", path, tc.wantPath)
				}
			}
			cur := e.Current()
			if cur.Selected != tc.wantSelected || cur.Target != tc.wantTarget {
				t.Errorf("selected/target = %d/%d, want %d/%d", cur.Selected, cur.Target, tc.wantSelected, tc.wantTarget)
			}
		})
	}
}

func TestExplorer_BackKeepsCallerSelection(t *testing.T) {
	e, err := flow.NewExplorer(newSource(), sym("handler"))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Enter(); err != nil {
		t.Fatal(err)
	}
	e.Back()
	e.Move(1)
	e.Move(-1)
	if got := e.Current().Selected; got != 0 {
		t.Errorf("Selected = %d, want 0", got)
	}
}

func TestNewExplorer_UnknownStart(t *testing.T) {
	if _, err := flow.NewExplorer(newSource(), sym("nope")); !errors.Is(err, flow.ErrNoSource) {
		t.Errorf("err = %v, want ErrNoSource", err)
	}
}

func TestExplorer_Up(t *testing.T) {
	tests := []struct {
		name         string
		start        string
		descendFirst bool
		refIndex     int
		wantPath     []string
		wantSelected int
		wantCursor   int
		wantErr      error
	}{
		{
			name:         "success - up from root puts the caller first with the reference selected",
			start:        "usecase",
			wantPath:     []string{"handler", "usecase"},
			wantSelected: 0,
			wantCursor:   0,
		},
		{
			name:         "success - up selects the call that targets the previous function, not the first call",
			start:        "repoB",
			wantPath:     []string{"service", "repoB"},
			wantSelected: 1,
		},
		{
			name:         "success - up after descending replaces the earlier path with the caller",
			start:        "handler",
			descendFirst: true,
			refIndex:     0,
			wantPath:     []string{"handler", "usecase"},
			wantSelected: 0,
		},
		{
			name:     "error - caller without source keeps state",
			start:    "orphan",
			wantPath: []string{"orphan"},
			wantErr:  flow.ErrNoSource,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src := newSource()
			e, err := flow.NewExplorer(src, sym("handler"))
			if tc.start != "handler" {
				src.calls["orphan"] = nil
				delete(src.calls, "ghost")
				e, err = flow.NewExplorer(src, sym(tc.start))
			}
			if err != nil {
				t.Fatalf("NewExplorer: %v", err)
			}
			if tc.descendFirst {
				if err := e.Enter(); err != nil {
					t.Fatal(err)
				}
			}
			refs, err := e.Callers()
			if err != nil {
				t.Fatalf("Callers: %v", err)
			}
			if tc.wantErr == nil && tc.refIndex >= len(refs) {
				t.Fatalf("only %d callers", len(refs))
			}
			ref := refs[tc.refIndex]
			err = e.Up(ref)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			var path []string
			for _, f := range e.Frames() {
				path = append(path, f.Symbol.ID)
			}
			if len(path) != len(tc.wantPath) {
				t.Fatalf("path = %v, want %v", path, tc.wantPath)
			}
			for i := range path {
				if path[i] != tc.wantPath[i] {
					t.Fatalf("path = %v, want %v", path, tc.wantPath)
				}
			}
			if e.Cursor() != tc.wantCursor || e.Current().Selected != tc.wantSelected {
				t.Errorf("cursor/selected = %d/%d, want %d/%d", e.Cursor(), e.Current().Selected, tc.wantCursor, tc.wantSelected)
			}
		})
	}
}

func TestExplorer_Locations(t *testing.T) {
	tests := []struct {
		name       string
		start      string
		steps      func(e *flow.Explorer)
		wantSource flow.Location
		wantTarget flow.Location
		wantErr    error
	}{
		{
			name:       "success - source is the selected call line, target is the callee definition",
			start:      "handler",
			wantSource: flow.Location{File: "/src/call.go", Line: 10},
			wantTarget: flow.Location{File: "/src/usecase.go", Line: 100},
		},
		{
			name:       "success - selection moves both locations",
			start:      "handler",
			steps:      func(e *flow.Explorer) { e.Move(1) },
			wantSource: flow.Location{File: "/src/call.go", Line: 20},
			wantTarget: flow.Location{File: "/src/log.go", Line: 100},
		},
		{
			name:       "success - cycling candidates changes the target only",
			start:      "usecase",
			steps:      func(e *flow.Explorer) { e.CycleTarget() },
			wantSource: flow.Location{File: "/src/call.go", Line: 5},
			wantTarget: flow.Location{File: "/src/repoB.go", Line: 100},
		},
		{
			name:       "success - function without calls falls back to its definition",
			start:      "repoA",
			wantSource: flow.Location{File: "/src/repoA.go", Line: 100},
			wantErr:    flow.ErrNoTarget,
		},
		{
			name:       "error - unresolved call has a source line but no target",
			start:      "handler",
			steps:      func(e *flow.Explorer) { e.Move(2) },
			wantSource: flow.Location{File: "/src/call.go", Line: 30},
			wantErr:    flow.ErrNoTarget,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e, err := flow.NewExplorer(newSource(), sym(tc.start))
			if err != nil {
				t.Fatal(err)
			}
			if tc.steps != nil {
				tc.steps(e)
			}
			if got := e.SourceLocation(); got != tc.wantSource {
				t.Errorf("SourceLocation = %+v, want %+v", got, tc.wantSource)
			}
			got, err := e.TargetLocation()
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("TargetLocation err = %v, want %v", err, tc.wantErr)
			}
			if got != tc.wantTarget {
				t.Errorf("TargetLocation = %+v, want %+v", got, tc.wantTarget)
			}
		})
	}
}
