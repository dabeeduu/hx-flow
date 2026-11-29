package session

import (
	"fmt"

	"github.com/dabeeduu/hx-flow/internal/cache"
	"github.com/dabeeduu/hx-flow/internal/flow"
)

type Origin string

const (
	OriginFresh Origin = "fresh cache"
	OriginStale Origin = "stale cache"
	OriginCold  Origin = "no cache"
)

type Navigator interface {
	flow.Source
	EnclosingFunc(file string, line int) (flow.Symbol, error)
	Warnings() []string
}

type Analysis interface {
	Navigator
	Index() *flow.Index
}

type Loader func(root string) (Analysis, error)

type Session struct {
	Source Navigator
	Origin Origin
	// Refresh is nil when the source is already current. Otherwise it builds the
	// up-to-date index and stores it; on a save failure it still returns the index.
	Refresh func() (*flow.Index, error)
}

func Open(store cache.Store, root string, load Loader) (Session, error) {
	fingerprint, err := cache.Fingerprint(root)
	if err != nil {
		return Session{}, fmt.Errorf("fingerprint %s: %w", root, err)
	}
	cached, err := store.Load(root)
	switch {
	case err == nil && cached.Fingerprint == fingerprint:
		return Session{Source: cached, Origin: OriginFresh}, nil
	case err == nil:
		return Session{Source: cached, Origin: OriginStale, Refresh: func() (*flow.Index, error) {
			analysis, err := load(root)
			if err != nil {
				return nil, err
			}
			return storeIndex(store, root, fingerprint, analysis)
		}}, nil
	}

	analysis, err := load(root)
	if err != nil {
		return Session{}, err
	}
	return Session{Source: analysis, Origin: OriginCold, Refresh: func() (*flow.Index, error) {
		return storeIndex(store, root, fingerprint, analysis)
	}}, nil
}

func storeIndex(store cache.Store, root, fingerprint string, analysis Analysis) (*flow.Index, error) {
	ix := analysis.Index()
	ix.Fingerprint = fingerprint
	if err := store.Save(root, ix); err != nil {
		return ix, fmt.Errorf("cache not saved: %w", err)
	}
	return ix, nil
}
