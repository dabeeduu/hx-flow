package cache_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dabeeduu/hx-flow/internal/cache"
	"github.com/dabeeduu/hx-flow/internal/flow"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func fingerprintOf(t *testing.T, root string) string {
	t.Helper()
	fp, err := cache.Fingerprint(root)
	if err != nil {
		t.Fatalf("Fingerprint: %v", err)
	}
	return fp
}

func TestFingerprint(t *testing.T) {
	base := map[string]string{
		"go.mod":            "module x\n",
		"go.sum":            "",
		"a.go":              "package x\n",
		"pkg/b.go":          "package pkg\n",
		"README.md":         "docs",
		".git/x.go":         "ignored",
		"node_modules/y.go": "ignored",
	}
	tests := []struct {
		name       string
		mutate     func(t *testing.T, root string)
		wantChange bool
	}{
		{"success - untouched tree is stable", func(t *testing.T, root string) {}, false},
		{"success - mtime only change is ignored", func(t *testing.T, root string) {
			later := time.Now().Add(time.Hour)
			if err := os.Chtimes(filepath.Join(root, "a.go"), later, later); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"success - non-go file is ignored", func(t *testing.T, root string) {
			writeFiles(t, root, map[string]string{"README.md": "changed"})
		}, false},
		{"success - vcs and node_modules are ignored", func(t *testing.T, root string) {
			writeFiles(t, root, map[string]string{".git/x.go": "changed", "node_modules/y.go": "changed"})
		}, false},
		{"success - go source edit changes it", func(t *testing.T, root string) {
			writeFiles(t, root, map[string]string{"pkg/b.go": "package pkg\n// edit\n"})
		}, true},
		{"success - new go file changes it", func(t *testing.T, root string) {
			writeFiles(t, root, map[string]string{"c.go": "package x\n"})
		}, true},
		{"success - removed go file changes it", func(t *testing.T, root string) {
			if err := os.Remove(filepath.Join(root, "a.go")); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"success - go.mod change changes it", func(t *testing.T, root string) {
			writeFiles(t, root, map[string]string{"go.mod": "module y\n"})
		}, true},
		{"success - go.sum change changes it", func(t *testing.T, root string) {
			writeFiles(t, root, map[string]string{"go.sum": "dep v1 h1:abc\n"})
		}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFiles(t, root, base)
			before := fingerprintOf(t, root)
			tc.mutate(t, root)
			after := fingerprintOf(t, root)
			if (before != after) != tc.wantChange {
				t.Errorf("changed = %v, want %v", before != after, tc.wantChange)
			}
		})
	}
}

func sampleIndex(fingerprint string) *flow.Index {
	return flow.NewIndex(fingerprint, []flow.IndexedFunc{{
		Symbol: flow.Symbol{ID: "pkg.Do", Name: "Do", File: "/src/a.go", StartLine: 3, EndLine: 9},
		Calls: []flow.CallSite{{
			CallerID: "pkg.Do", Expr: "helper()", File: "/src/a.go", Line: 5,
			DispatchKind: flow.DispatchStatic, ResolutionStatus: flow.Resolved,
			Targets: []flow.Symbol{{ID: "pkg.helper", Name: "helper", File: "/src/a.go", StartLine: 12, EndLine: 14}},
		}},
	}, {
		Symbol: flow.Symbol{ID: "pkg.helper", Name: "helper", File: "/src/a.go", StartLine: 12, EndLine: 14},
	}}, []string{"warn"})
}

func TestStore_RoundTrip(t *testing.T) {
	store := cache.Store{Dir: t.TempDir()}
	if err := store.Save("/repo", sampleIndex("fp-1")); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := store.Load("/repo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Fingerprint != "fp-1" || len(got.Warnings()) != 1 {
		t.Errorf("fingerprint/warnings = %q/%v", got.Fingerprint, got.Warnings())
	}
	sym, err := got.EnclosingFunc("/src/a.go", 4)
	if err != nil || sym.ID != "pkg.Do" {
		t.Fatalf("EnclosingFunc = %+v, %v", sym, err)
	}
	refs, err := got.References(flow.Symbol{ID: "pkg.helper"})
	if err != nil || len(refs) != 1 || refs[0].From.ID != "pkg.Do" {
		t.Errorf("References = %+v, %v", refs, err)
	}
	entries, _ := os.ReadDir(store.Dir)
	if len(entries) != 1 {
		t.Errorf("want exactly one cache file and no temp leftovers, got %d entries", len(entries))
	}
}

func TestStore_LoadMisses(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, store cache.Store)
	}{
		{"error - nothing saved yet", func(t *testing.T, store cache.Store) {}},
		{"error - other root does not share the cache", func(t *testing.T, store cache.Store) {
			if err := store.Save("/other", sampleIndex("fp")); err != nil {
				t.Fatal(err)
			}
		}},
		{"error - corrupted file", func(t *testing.T, store cache.Store) {
			if err := store.Save("/repo", sampleIndex("fp")); err != nil {
				t.Fatal(err)
			}
			entries, _ := os.ReadDir(store.Dir)
			for _, e := range entries {
				if err := os.WriteFile(filepath.Join(store.Dir, e.Name()), []byte("not gob"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}},
		{"error - schema from another version", func(t *testing.T, store cache.Store) {
			old := sampleIndex("fp")
			old.Schema = flow.IndexSchemaVersion + 1
			if err := store.Save("/repo", old); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := cache.Store{Dir: t.TempDir()}
			tc.setup(t, store)
			if _, err := store.Load("/repo"); !errors.Is(err, cache.ErrMiss) {
				t.Errorf("err = %v, want ErrMiss", err)
			}
		})
	}
}
