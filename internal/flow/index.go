package flow

import (
	"fmt"
	"path/filepath"
	"sort"
	"sync"
)

const IndexSchemaVersion = 1

type IndexedFunc struct {
	Symbol Symbol
	Calls  []CallSite
}

// Index is a serializable snapshot of every function and its outgoing calls,
// answering the same questions as the live analyzer without go/types.
type Index struct {
	Schema      int
	Fingerprint string
	Funcs       []IndexedFunc
	Notes       []string

	once       sync.Once
	byID       map[string]int
	canonFiles []string
	refs       map[string][]Reference
}

func NewIndex(fingerprint string, funcs []IndexedFunc, warnings []string) *Index {
	return &Index{Schema: IndexSchemaVersion, Fingerprint: fingerprint, Funcs: funcs, Notes: warnings}
}

func (ix *Index) Warnings() []string { return ix.Notes }

func (ix *Index) Lookup(id string) (Symbol, bool) {
	ix.prepare()
	i, ok := ix.byID[id]
	if !ok {
		return Symbol{}, false
	}
	return ix.Funcs[i].Symbol, true
}

func (ix *Index) Calls(sym Symbol) ([]CallSite, error) {
	ix.prepare()
	i, ok := ix.byID[sym.ID]
	if !ok {
		return nil, fmt.Errorf("function %q is not in the index", sym.ID)
	}
	return ix.Funcs[i].Calls, nil
}

func (ix *Index) References(sym Symbol) ([]Reference, error) {
	ix.prepare()
	return ix.refs[sym.ID], nil
}

func (ix *Index) EnclosingFunc(file string, line int) (Symbol, error) {
	ix.prepare()
	want := CanonicalPath(file)
	for i, f := range ix.Funcs {
		if ix.canonFiles[i] == want && line >= f.Symbol.StartLine && line <= f.Symbol.EndLine {
			return f.Symbol, nil
		}
	}
	return Symbol{}, fmt.Errorf("no function at %s:%d", file, line)
}

func (ix *Index) prepare() {
	ix.once.Do(func() {
		ix.byID = make(map[string]int, len(ix.Funcs))
		ix.canonFiles = make([]string, len(ix.Funcs))
		ix.refs = map[string][]Reference{}
		for i, f := range ix.Funcs {
			ix.byID[f.Symbol.ID] = i
			ix.canonFiles[i] = CanonicalPath(f.Symbol.File)
			for _, c := range f.Calls {
				for _, t := range c.Targets {
					ix.refs[t.ID] = append(ix.refs[t.ID], Reference{
						From: f.Symbol, File: c.File, Line: c.Line, Expr: c.Expr,
						Kind: c.DispatchKind, Status: c.ResolutionStatus,
					})
				}
			}
		}
		for _, refs := range ix.refs {
			sort.SliceStable(refs, func(i, j int) bool {
				if refs[i].File != refs[j].File {
					return refs[i].File < refs[j].File
				}
				return refs[i].Line < refs[j].Line
			})
		}
	})
}

func CanonicalPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	return filepath.Clean(p)
}
