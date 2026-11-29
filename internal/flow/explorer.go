package flow

import (
	"errors"
	"fmt"
)

var (
	ErrNoTarget = errors.New("call has no resolved target")
	ErrNoSource = errors.New("no source available for function")
)

type Source interface {
	Calls(Symbol) ([]CallSite, error)
	References(Symbol) ([]Reference, error)
}

type Frame struct {
	Symbol   Symbol
	Calls    []CallSite
	Selected int
	Target   int
}

type Explorer struct {
	source Source
	frames []Frame
	cursor int
}

func NewExplorer(source Source, start Symbol) (*Explorer, error) {
	frame, err := openFrame(source, start)
	if err != nil {
		return nil, err
	}
	return &Explorer{source: source, frames: []Frame{frame}}, nil
}

func openFrame(source Source, sym Symbol) (Frame, error) {
	calls, err := source.Calls(sym)
	if err != nil {
		return Frame{}, fmt.Errorf("%w: %s: %v", ErrNoSource, sym.Name, err)
	}
	return Frame{Symbol: sym, Calls: calls}, nil
}

func (e *Explorer) Frames() []Frame { return e.frames }

func (e *Explorer) Cursor() int { return e.cursor }

func (e *Explorer) Current() *Frame { return &e.frames[e.cursor] }

func (e *Explorer) Move(delta int) {
	cur := e.Current()
	last := len(cur.Calls) - 1
	if last < 0 {
		return
	}
	next := cur.Selected + delta
	if next < 0 {
		next = 0
	}
	if next > last {
		next = last
	}
	if next != cur.Selected {
		cur.Selected, cur.Target = next, 0
	}
}

func (e *Explorer) CycleTarget() {
	cur := e.Current()
	site, ok := cur.SelectedCall()
	if !ok || len(site.Targets) == 0 {
		return
	}
	cur.Target = (cur.Target + 1) % len(site.Targets)
}

func (e *Explorer) Enter() error {
	cur := e.Current()
	site, ok := cur.SelectedCall()
	if !ok || len(site.Targets) == 0 {
		return ErrNoTarget
	}
	frame, err := openFrame(e.source, site.Targets[cur.Target])
	if err != nil {
		return err
	}
	e.frames = append(e.frames[:e.cursor+1], frame)
	e.cursor++
	return nil
}

func (e *Explorer) Back() {
	if e.cursor > 0 {
		e.frames = e.frames[:e.cursor]
		e.cursor--
	}
}

func (e *Explorer) Callers() ([]Reference, error) {
	return e.source.References(e.Current().Symbol)
}

// Up replaces the path above the current function with the caller found at ref,
// preselecting the call that leads back down to the current function.
func (e *Explorer) Up(ref Reference) error {
	callee := e.Current().Symbol
	frame, err := openFrame(e.source, ref.From)
	if err != nil {
		return err
	}
	frame.Selected, frame.Target = indexOfCallTo(frame.Calls, callee.ID, ref.Line)
	e.frames = append([]Frame{frame}, e.frames[e.cursor:]...)
	e.cursor = 0
	return nil
}

func indexOfCallTo(calls []CallSite, targetID string, line int) (call, target int) {
	for i, c := range calls {
		if c.Line != line {
			continue
		}
		for j, t := range c.Targets {
			if t.ID == targetID {
				return i, j
			}
		}
	}
	return 0, 0
}

func (f *Frame) SelectedCall() (CallSite, bool) {
	if f.Selected < 0 || f.Selected >= len(f.Calls) {
		return CallSite{}, false
	}
	return f.Calls[f.Selected], true
}

// SourceLocation is the line the user is looking at: the selected call, or the function start.
func (e *Explorer) SourceLocation() Location {
	cur := e.Current()
	if site, ok := cur.SelectedCall(); ok {
		return Location{File: site.File, Line: site.Line}
	}
	return Location{File: cur.Symbol.File, Line: cur.Symbol.StartLine}
}

func (e *Explorer) TargetLocation() (Location, error) {
	cur := e.Current()
	site, ok := cur.SelectedCall()
	if !ok || len(site.Targets) == 0 {
		return Location{}, ErrNoTarget
	}
	target := site.Targets[cur.Target]
	return Location{File: target.File, Line: target.StartLine}, nil
}

type symbolLookup interface {
	Lookup(id string) (Symbol, bool)
}

// Rebase moves every frame onto a fresher source, keeping the user's place.
// Frames whose function no longer exists are left untouched; their count is returned.
func (e *Explorer) Rebase(source Source) (stale int) {
	e.source = source
	lookup, canLookup := source.(symbolLookup)
	for i := range e.frames {
		frame := &e.frames[i]
		calls, err := source.Calls(frame.Symbol)
		if err != nil {
			stale++
			continue
		}
		if canLookup {
			if sym, ok := lookup.Lookup(frame.Symbol.ID); ok {
				frame.Symbol = sym
			}
		}
		frame.Selected, frame.Target = reselect(*frame, calls)
		frame.Calls = calls
	}
	return stale
}

func reselect(old Frame, calls []CallSite) (selected, target int) {
	prev, ok := old.SelectedCall()
	if !ok || len(calls) == 0 {
		return 0, 0
	}
	var prevTargetID string
	if old.Target < len(prev.Targets) {
		prevTargetID = prev.Targets[old.Target].ID
	}
	for i, c := range calls {
		if c.Expr != prev.Expr || firstTargetID(c) != firstTargetID(prev) {
			continue
		}
		for j, t := range c.Targets {
			if t.ID == prevTargetID {
				return i, j
			}
		}
		return i, 0
	}
	if old.Selected < len(calls) {
		return old.Selected, 0
	}
	return len(calls) - 1, 0
}

func firstTargetID(c CallSite) string {
	if len(c.Targets) == 0 {
		return ""
	}
	return c.Targets[0].ID
}
