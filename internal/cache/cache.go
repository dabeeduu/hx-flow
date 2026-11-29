package cache

import (
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dabeeduu/hx-flow/internal/flow"
)

var ErrMiss = errors.New("no usable cache")

type Store struct {
	Dir string
}

func DefaultStore() (Store, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return Store{}, err
	}
	return Store{Dir: filepath.Join(base, "hx-flow")}, nil
}

func (s Store) Load(root string) (*flow.Index, error) {
	f, err := os.Open(s.path(root))
	if err != nil {
		return nil, ErrMiss
	}
	defer f.Close()
	var ix flow.Index
	if err := gob.NewDecoder(f).Decode(&ix); err != nil || ix.Schema != flow.IndexSchemaVersion {
		return nil, ErrMiss
	}
	return &ix, nil
}

// Save writes through a temp file and renames, so concurrent hx-flow processes never see a torn file.
func (s Store) Save(root string, ix *flow.Index) error {
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, "tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := gob.NewEncoder(tmp).Encode(ix); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path(root))
}

func (s Store) path(root string) string {
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(s.Dir, hex.EncodeToString(sum[:8])+".gob")
}

var skippedDirs = map[string]bool{".git": true, "node_modules": true}

// Fingerprint hashes the content of every Go source and module file under root;
// mtimes are ignored so a checkout or touch does not invalidate the cache.
func Fingerprint(root string) (string, error) {
	var paths []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skippedDirs[d.Name()] && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		if isTracked(d.Name()) {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(paths)

	h := sha256.New()
	for _, p := range paths {
		rel, _ := filepath.Rel(root, p)
		io.WriteString(h, rel+"\x00")
		f, err := os.Open(p)
		if err != nil {
			return "", err
		}
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return "", err
		}
		io.WriteString(h, "\x00")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func isTracked(name string) bool {
	return strings.HasSuffix(name, ".go") || name == "go.mod" || name == "go.sum" || name == "go.work"
}
