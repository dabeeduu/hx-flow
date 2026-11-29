package golang_test

import (
	"path/filepath"
	"testing"

	"github.com/dabeeduu/hx-flow/internal/analyzer/golang"
	"github.com/dabeeduu/hx-flow/internal/flow"
)

func loadBasic(t *testing.T) (*golang.Analyzer, string) {
	t.Helper()
	dir, err := filepath.Abs("../../../testdata/basic")
	if err != nil {
		t.Fatal(err)
	}
	a, err := golang.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return a, filepath.Join(dir, "basic.go")
}

func TestEnclosingFunc(t *testing.T) {
	a, file := loadBasic(t)
	tests := []struct {
		name     string
		line     int
		wantName string
		wantErr  bool
	}{
		{"success - first line of method", 11, "(*Usecase).Create", false},
		{"success - inside method body", 12, "(*Usecase).Create", false},
		{"success - last line of method", 14, "(*Usecase).Create", false},
		{"success - plain function", 17, "helper", false},
		{"error - line between declarations", 15, "", true},
		{"error - line outside any function", 3, "", true},
		{"error - line beyond file", 999, "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := a.EnclosingFunc(file, tc.line)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if err == nil && got.Name != tc.wantName {
				t.Errorf("Name = %q, want %q", got.Name, tc.wantName)
			}
		})
	}
}

func TestCalls(t *testing.T) {
	a, file := loadBasic(t)
	type wantCall struct {
		expr    string
		line    int
		kind    flow.DispatchKind
		status  flow.ResolutionStatus
		targets []string
	}
	tests := []struct {
		name     string
		line     int
		wantCall []wantCall
	}{
		{
			name: "success - static call and interface call with implementation candidate",
			line: 12,
			wantCall: []wantCall{
				{"helper(name)", 12, flow.DispatchStatic, flow.Resolved, []string{"helper"}},
				{"u.repo.Create(name)", 13, flow.DispatchInterface, flow.Candidates, []string{"(*Usecase).Create", "(memRepo).Create"}},
			},
		},
		{
			name: "success - external package call is resolved with qualified name",
			line: 17,
			wantCall: []wantCall{
				{"strings.ToUpper(s)", 17, flow.DispatchStatic, flow.Resolved, []string{"strings.ToUpper"}},
			},
		},
		{
			name: "success - method value passed as argument is reported as a value reference, in evaluation order",
			line: 29,
			wantCall: []wantCall{
				{"u.Create", 29, flow.DispatchValue, flow.Resolved, []string{"(*Usecase).Create"}},
				{"add(u.Create)", 29, flow.DispatchDynamic, flow.Unresolved, nil},
			},
		},
		{
			name: "success - call through func value is unresolved, not fabricated",
			line: 25,
			wantCall: []wantCall{
				{"fn()", 25, flow.DispatchDynamic, flow.Unresolved, nil},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sym, err := a.EnclosingFunc(file, tc.line)
			if err != nil {
				t.Fatalf("EnclosingFunc: %v", err)
			}
			calls, err := a.Calls(sym)
			if err != nil {
				t.Fatalf("Calls: %v", err)
			}
			if len(calls) != len(tc.wantCall) {
				t.Fatalf("got %d calls %+v, want %d", len(calls), calls, len(tc.wantCall))
			}
			for i, w := range tc.wantCall {
				c := calls[i]
				if c.Expr != w.expr || c.Line != w.line || c.DispatchKind != w.kind || c.ResolutionStatus != w.status {
					t.Errorf("call[%d] = {%q line %d %s %s}, want {%q line %d %s %s}",
						i, c.Expr, c.Line, c.DispatchKind, c.ResolutionStatus, w.expr, w.line, w.kind, w.status)
				}
				var names []string
				for _, s := range c.Targets {
					names = append(names, s.Name)
				}
				if len(names) != len(w.targets) {
					t.Errorf("call[%d] targets = %v, want %v", i, names, w.targets)
					continue
				}
				for j := range names {
					if names[j] != w.targets[j] {
						t.Errorf("call[%d] targets = %v, want %v", i, names, w.targets)
					}
				}
			}
		})
	}
}

func TestLoadToleratesBrokenPackages(t *testing.T) {
	dir, err := filepath.Abs("../../../testdata/partial")
	if err != nil {
		t.Fatal(err)
	}
	a, err := golang.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	sym, err := a.EnclosingFunc(filepath.Join(dir, "good.go"), 3)
	if err != nil || sym.Name != "Good" {
		t.Errorf("EnclosingFunc = %+v, %v; want Good", sym, err)
	}
	if len(a.Warnings()) == 0 {
		t.Error("want a warning for the broken package")
	}
}

func TestReferences(t *testing.T) {
	a, file := loadBasic(t)
	type wantRef struct {
		from string
		line int
		kind flow.DispatchKind
	}
	tests := []struct {
		name string
		line int
		want []wantRef
	}{
		{
			name: "success - plain callers sorted by position",
			line: 17,
			want: []wantRef{
				{"(*Usecase).Create", 12, flow.DispatchStatic},
				{"caller", 33, flow.DispatchStatic},
				{"longCall", 37, flow.DispatchStatic},
			},
		},
		{
			name: "success - method value (route-style registration) and interface candidate caller",
			line: 12,
			want: []wantRef{
				{"(*Usecase).Create", 13, flow.DispatchInterface},
				{"register", 29, flow.DispatchValue},
			},
		},
		{
			name: "success - function nobody references has no callers",
			line: 33,
			want: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sym, err := a.EnclosingFunc(file, tc.line)
			if err != nil {
				t.Fatalf("EnclosingFunc: %v", err)
			}
			refs, err := a.References(sym)
			if err != nil {
				t.Fatalf("References: %v", err)
			}
			if len(refs) != len(tc.want) {
				t.Fatalf("got %d refs %+v, want %d", len(refs), refs, len(tc.want))
			}
			for i, w := range tc.want {
				r := refs[i]
				if r.From.Name != w.from || r.Line != w.line || r.Kind != w.kind {
					t.Errorf("ref[%d] = {%s L%d %s}, want {%s L%d %s}", i, r.From.Name, r.Line, r.Kind, w.from, w.line, w.kind)
				}
			}
		})
	}
}

func TestIndex(t *testing.T) {
	a, file := loadBasic(t)
	ix := a.Index()

	create, err := ix.EnclosingFunc(file, 12)
	if err != nil || create.Name != "(*Usecase).Create" {
		t.Fatalf("EnclosingFunc = %+v, %v", create, err)
	}
	tests := []struct {
		name      string
		line      int
		wantCalls []string
	}{
		{"success - index calls match the live analyzer", 12, []string{"helper(name)", "u.repo.Create(name)"}},
		{"success - value reference is indexed too", 29, []string{"u.Create", "add(u.Create)"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sym, err := a.EnclosingFunc(file, tc.line)
			if err != nil {
				t.Fatal(err)
			}
			live, err := a.Calls(sym)
			if err != nil {
				t.Fatal(err)
			}
			indexed, err := ix.Calls(sym)
			if err != nil {
				t.Fatalf("index Calls: %v", err)
			}
			if len(indexed) != len(tc.wantCalls) || len(live) != len(indexed) {
				t.Fatalf("live %d, indexed %d, want %d", len(live), len(indexed), len(tc.wantCalls))
			}
			for i, want := range tc.wantCalls {
				if indexed[i].Expr != want || live[i].Expr != want {
					t.Errorf("call[%d] indexed %q live %q, want %q", i, indexed[i].Expr, live[i].Expr, want)
				}
			}
		})
	}
}

func TestAnalyzer_ConcurrentUse(t *testing.T) {
	a, file := loadBasic(t)
	sym, err := a.EnclosingFunc(file, 12)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.Index()
	}()
	for i := 0; i < 20; i++ {
		if _, err := a.Calls(sym); err != nil {
			t.Fatal(err)
		}
	}
	<-done
}
