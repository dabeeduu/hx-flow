package session_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/dabeeduu/hx-flow/internal/cache"
	"github.com/dabeeduu/hx-flow/internal/flow"
	"github.com/dabeeduu/hx-flow/internal/session"
)

type fakeAnalysis struct{ ix *flow.Index }

func (f fakeAnalysis) Calls(s flow.Symbol) ([]flow.CallSite, error) { return f.ix.Calls(s) }
func (f fakeAnalysis) References(s flow.Symbol) ([]flow.Reference, error) {
	return f.ix.References(s)
}
func (f fakeAnalysis) EnclosingFunc(file string, line int) (flow.Symbol, error) {
	return f.ix.EnclosingFunc(file, line)
}
func (f fakeAnalysis) Warnings() []string { return f.ix.Warnings() }
func (f fakeAnalysis) Index() *flow.Index { return f.ix }

type loader struct {
	calls int
	err   error
	funcs []flow.IndexedFunc
}

func (l *loader) load(root string) (session.Analysis, error) {
	l.calls++
	if l.err != nil {
		return nil, l.err
	}
	return fakeAnalysis{flow.NewIndex("", l.funcs, nil)}, nil
}

func fixture(t *testing.T) (root string, store cache.Store) {
	t.Helper()
	root = t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, cache.Store{Dir: t.TempDir()}
}

func funcsNamed(file string, names ...string) []flow.IndexedFunc {
	var out []flow.IndexedFunc
	for i, n := range names {
		out = append(out, flow.IndexedFunc{Symbol: flow.Symbol{ID: n, Name: n, File: file, StartLine: i*10 + 1, EndLine: i*10 + 9}})
	}
	return out
}

func hasFunc(t *testing.T, s session.Session, file string, line int, want string) bool {
	t.Helper()
	sym, err := s.Source.EnclosingFunc(file, line)
	return err == nil && sym.ID == want
}

func TestOpen_ColdThenFresh(t *testing.T) {
	root, store := fixture(t)
	l := &loader{funcs: funcsNamed("/src/a.go", "first")}

	cold, err := session.Open(store, root, l.load)
	if err != nil {
		t.Fatal(err)
	}
	if cold.Origin != session.OriginCold || cold.Refresh == nil || l.calls != 1 {
		t.Fatalf("origin/refresh/loads = %v/%v/%d, want cold/non-nil/1", cold.Origin, cold.Refresh != nil, l.calls)
	}
	if !hasFunc(t, cold, "/src/a.go", 3, "first") {
		t.Error("cold session should answer from the live analysis")
	}
	if _, err := cold.Refresh(); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if l.calls != 1 {
		t.Errorf("cold refresh must reuse the loaded analysis, loads = %d", l.calls)
	}

	fresh, err := session.Open(store, root, l.load)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Origin != session.OriginFresh || fresh.Refresh != nil || l.calls != 1 {
		t.Errorf("origin/refresh/loads = %v/%v/%d, want fresh/nil/1", fresh.Origin, fresh.Refresh != nil, l.calls)
	}
	if !hasFunc(t, fresh, "/src/a.go", 3, "first") {
		t.Error("fresh session should answer from the cache")
	}
}

func TestOpen_StaleCacheIsServedThenRefreshed(t *testing.T) {
	root, store := fixture(t)
	l := &loader{funcs: funcsNamed("/src/a.go", "old")}
	cold, err := session.Open(store, root, l.load)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cold.Refresh(); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n// edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l.funcs = funcsNamed("/src/a.go", "new")
	loadsBefore := l.calls

	stale, err := session.Open(store, root, l.load)
	if err != nil {
		t.Fatal(err)
	}
	if stale.Origin != session.OriginStale || stale.Refresh == nil {
		t.Fatalf("origin/refresh = %v/%v, want stale/non-nil", stale.Origin, stale.Refresh != nil)
	}
	if l.calls != loadsBefore {
		t.Error("serving a stale cache must not load packages up front")
	}
	if !hasFunc(t, stale, "/src/a.go", 3, "old") {
		t.Error("stale session should answer from the old cache")
	}

	ix, err := stale.Refresh()
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if l.calls != loadsBefore+1 {
		t.Errorf("loads = %d, want %d", l.calls, loadsBefore+1)
	}
	if sym, err := ix.EnclosingFunc("/src/a.go", 3); err != nil || sym.ID != "new" {
		t.Errorf("refreshed index = %+v, %v; want new", sym, err)
	}

	again, err := session.Open(store, root, l.load)
	if err != nil || again.Origin != session.OriginFresh {
		t.Errorf("after refresh: origin = %v, err = %v; want fresh", again.Origin, err)
	}
}

func TestOpen_Failures(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"error - cold load failure is returned", func(t *testing.T) {
			root, store := fixture(t)
			if _, err := session.Open(store, root, (&loader{err: boom}).load); !errors.Is(err, boom) {
				t.Errorf("err = %v, want boom", err)
			}
		}},
		{"error - failed refresh keeps the old cache usable", func(t *testing.T) {
			root, store := fixture(t)
			l := &loader{funcs: funcsNamed("/src/a.go", "old")}
			cold, _ := session.Open(store, root, l.load)
			if _, err := cold.Refresh(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n// edited\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			l.err = boom
			stale, err := session.Open(store, root, l.load)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := stale.Refresh(); !errors.Is(err, boom) {
				t.Errorf("Refresh err = %v, want boom", err)
			}
			if again, err := session.Open(store, root, l.load); err != nil || again.Origin != session.OriginStale {
				t.Errorf("origin = %v, err = %v; want stale cache still served", again.Origin, err)
			}
		}},
		{"error - unwritable cache still returns the fresh index with an error", func(t *testing.T) {
			root, _ := fixture(t)
			blocker := filepath.Join(t.TempDir(), "file")
			if err := os.WriteFile(blocker, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			store := cache.Store{Dir: filepath.Join(blocker, "sub")}
			l := &loader{funcs: funcsNamed("/src/a.go", "x")}
			cold, err := session.Open(store, root, l.load)
			if err != nil {
				t.Fatal(err)
			}
			ix, err := cold.Refresh()
			if err == nil || ix == nil {
				t.Errorf("Refresh = %v, %v; want index and save error", ix, err)
			}
		}},
		{"error - corrupt cache behaves like a miss", func(t *testing.T) {
			root, store := fixture(t)
			if err := os.MkdirAll(store.Dir, 0o755); err != nil {
				t.Fatal(err)
			}
			l := &loader{funcs: funcsNamed("/src/a.go", "x")}
			cold, _ := session.Open(store, root, l.load)
			if _, err := cold.Refresh(); err != nil {
				t.Fatal(err)
			}
			entries, _ := os.ReadDir(store.Dir)
			for _, e := range entries {
				os.WriteFile(filepath.Join(store.Dir, e.Name()), []byte("junk"), 0o644)
			}
			again, err := session.Open(store, root, l.load)
			if err != nil || again.Origin != session.OriginCold {
				t.Errorf("origin = %v, err = %v; want cold", again.Origin, err)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, tc.run)
	}
}
