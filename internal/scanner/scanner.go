package scanner

import (
	"io/fs"
	"path/filepath"
)

// WalkFunc is called for each file system entry visited by a Walker.
type WalkFunc func(path string, d fs.DirEntry, err error) error

// Walker abstracts filesystem traversal.
// The real implementation uses fs.WalkDir on the OS filesystem.
// Tests use fstest.MapFS without touching disk.
type Walker interface {
	Walk(root string, fn WalkFunc) error
}

// Config holds scanner configuration.
type Config struct {
	// Exclude is a list of directory base names to skip entirely
	// (e.g. ".git", "node_modules").
	Exclude []string
}

// FSWalker implements Walker against an fs.FS (real OS filesystem or test FS).
type FSWalker struct {
	fsys    fs.FS
	exclude map[string]bool
}

// NewFSWalker creates an FSWalker. cfg may be nil for default behaviour.
func NewFSWalker(fsys fs.FS, cfg *Config) *FSWalker {
	exclude := make(map[string]bool)
	if cfg != nil {
		for _, name := range cfg.Exclude {
			exclude[name] = true
		}
	}
	return &FSWalker{fsys: fsys, exclude: exclude}
}

// Walk traverses the filesystem rooted at root, calling fn for each entry.
func (w *FSWalker) Walk(root string, fn WalkFunc) error {
	return fs.WalkDir(w.fsys, root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			// Pass the error to the caller — they can decide to skip or abort.
			return fn(path, d, err)
		}
		if d.IsDir() && w.exclude[filepath.Base(path)] {
			return fs.SkipDir
		}
		return fn(path, d, nil)
	})
}
