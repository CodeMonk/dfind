package scanner

import (
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
)

// collectPaths runs the walker and returns all visited paths, sorted.
func collectPaths(t *testing.T, w Walker, root string) []string {
	t.Helper()
	var paths []string
	err := w.Walk(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	sort.Strings(paths)
	return paths
}

func TestFSWalker_VisitsAllFiles(t *testing.T) {
	mapFS := fstest.MapFS{
		"a.txt":       &fstest.MapFile{Data: []byte("a")},
		"sub/b.txt":   &fstest.MapFile{Data: []byte("b")},
		"sub/c.go":    &fstest.MapFile{Data: []byte("c")},
		"deep/d/e.md": &fstest.MapFile{Data: []byte("e")},
	}

	w := NewFSWalker(mapFS, nil)
	paths := collectPaths(t, w, ".")

	want := []string{"a.txt", "deep/d/e.md", "sub/b.txt", "sub/c.go"}
	if len(paths) != len(want) {
		t.Fatalf("got %v, want %v", paths, want)
	}
	for i, p := range paths {
		if p != want[i] {
			t.Errorf("paths[%d] = %q, want %q", i, p, want[i])
		}
	}
}

func TestFSWalker_ExcludesConfiguredDirs(t *testing.T) {
	mapFS := fstest.MapFS{
		"src/main.go":          &fstest.MapFile{Data: []byte("x")},
		".git/HEAD":            &fstest.MapFile{Data: []byte("x")},
		"node_modules/pkg.js":  &fstest.MapFile{Data: []byte("x")},
		"node_modules/sub/a":   &fstest.MapFile{Data: []byte("x")},
	}

	cfg := &Config{Exclude: []string{".git", "node_modules"}}
	w := NewFSWalker(mapFS, cfg)
	paths := collectPaths(t, w, ".")

	if len(paths) != 1 || paths[0] != "src/main.go" {
		t.Errorf("got %v, want [src/main.go]", paths)
	}
}

func TestFSWalker_EmptyFS(t *testing.T) {
	w := NewFSWalker(fstest.MapFS{}, nil)
	paths := collectPaths(t, w, ".")
	if len(paths) != 0 {
		t.Errorf("expected no paths, got %v", paths)
	}
}

func TestFSWalker_DeepNesting(t *testing.T) {
	mapFS := fstest.MapFS{
		"a/b/c/d/e/f.txt": &fstest.MapFile{Data: []byte("deep")},
	}
	w := NewFSWalker(mapFS, nil)
	paths := collectPaths(t, w, ".")
	if len(paths) != 1 || paths[0] != "a/b/c/d/e/f.txt" {
		t.Errorf("got %v", paths)
	}
}

func TestFSWalker_WalkFuncErrorPropagates(t *testing.T) {
	mapFS := fstest.MapFS{
		"a.txt": &fstest.MapFile{Data: []byte("a")},
	}
	w := NewFSWalker(mapFS, nil)
	var sentinelErr = fmt.Errorf("stop")
	err := w.Walk(".", func(path string, d fs.DirEntry, err error) error {
		if !d.IsDir() {
			return sentinelErr
		}
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "stop") {
		t.Errorf("expected sentinel error, got %v", err)
	}
}
