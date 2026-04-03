package scanner

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dave/dfind/internal/index"
)

// ---- fixture builders -------------------------------------------------------

func writeZip(t *testing.T, dest string, files map[string]string) {
	t.Helper()
	f, err := os.Create(dest)
	if err != nil {
		t.Fatalf("create zip %s: %v", dest, err)
	}
	defer f.Close()
	w := zip.NewWriter(f)
	for name, content := range files {
		fw, err := w.Create(name)
		if err != nil {
			t.Fatalf("zip entry %s: %v", name, err)
		}
		fw.Write([]byte(content))
	}
	w.Close()
}

func writeTarGz(t *testing.T, dest string, files map[string]string) {
	t.Helper()
	f, err := os.Create(dest)
	if err != nil {
		t.Fatalf("create tar.gz %s: %v", dest, err)
	}
	defer f.Close()
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	for name, content := range files {
		hdr := &tar.Header{
			Name:    name,
			Size:    int64(len(content)),
			Mode:    0o644,
			ModTime: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
		}
		tw.WriteHeader(hdr)
		tw.Write([]byte(content))
	}
	tw.Close()
	gw.Close()
}

// zipBytes returns a zip archive as bytes (for embedding inside another archive).
func zipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, content := range files {
		fw, err := w.Create(name)
		if err != nil {
			t.Fatalf("zipBytes entry %s: %v", name, err)
		}
		fw.Write([]byte(content))
	}
	w.Close()
	return buf.Bytes()
}

// tarGzBytes returns a .tar.gz archive as bytes.
func tarGzBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, content := range files {
		hdr := &tar.Header{
			Name:    name,
			Size:    int64(len(content)),
			Mode:    0o644,
			ModTime: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
		}
		tw.WriteHeader(hdr)
		tw.Write([]byte(content))
	}
	tw.Close()
	gw.Close()
	return buf.Bytes()
}

// debBytes creates a minimal .deb (ar format) with a data.tar.gz containing files.
func debBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	dataTarGz := tarGzBytes(t, files)

	var buf bytes.Buffer
	buf.WriteString("!<arch>\n")

	writeArMember := func(name string, data []byte) {
		// ar header: name(16) + mtime(12) + uid(6) + gid(6) + mode(8) + size(10) + end(2)
		header := make([]byte, 60)
		copy(header[0:], padRight(name, 16))
		copy(header[16:], padRight("0", 12))
		copy(header[28:], padRight("0", 6))
		copy(header[34:], padRight("0", 6))
		copy(header[40:], padRight("100644", 8))
		copy(header[48:], padRight(itoa(len(data)), 10))
		header[58] = '`'
		header[59] = '\n'
		buf.Write(header)
		buf.Write(data)
		if len(data)%2 != 0 {
			buf.WriteByte('\n') // ar padding
		}
	}

	writeArMember("debian-binary", []byte("2.0\n"))
	writeArMember("data.tar.gz", dataTarGz)
	return buf.Bytes()
}

func padRight(s string, n int) string {
	for len(s) < n {
		s += " "
	}
	return s[:n]
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	pos := 20
	for n > 0 {
		pos--
		buf[pos] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[pos:])
}

// ---- helpers ----------------------------------------------------------------

func expandPaths(t *testing.T, e *Expander, physPath string) []string {
	t.Helper()
	mtime := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	var paths []string
	if err := e.ExpandFile(physPath, mtime, func(rec index.FileRecord) error {
		paths = append(paths, rec.VirtualPath)
		return nil
	}); err != nil {
		t.Fatalf("ExpandFile %s: %v", physPath, err)
	}
	sort.Strings(paths)
	return paths
}

// ---- tests ------------------------------------------------------------------

func TestExpander_CanExpand(t *testing.T) {
	e := &Expander{MaxDepth: 3}
	cases := []struct {
		path string
		want bool
	}{
		{"archive.zip", true},
		{"archive.ZIP", true},
		{"file.tar.gz", true},
		{"file.tar.bz2", true},
		{"file.tar.xz", true},
		{"file.tar.zst", true},
		{"file.tar", true},
		{"file.tgz", true},
		{"file.tbz2", true},
		{"file.7z", true},
		{"file.rar", true},
		{"package.deb", true},
		{"package.rpm", true},
		{"notes.txt", false},
		{"photo.jpg", false},
		{"file.gz", false}, // bare .gz is a compression, not an archive
	}
	for _, tc := range cases {
		got := e.CanExpand(tc.path)
		if got != tc.want {
			t.Errorf("CanExpand(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestExpander_SimpleZip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "simple.zip")
	writeZip(t, p, map[string]string{
		"a.txt":   "hello",
		"b/c.txt": "world",
	})

	e := &Expander{MaxDepth: 3}
	paths := expandPaths(t, e, p)

	want := []string{
		p + "::a.txt",
		p + "::b/c.txt",
	}
	sort.Strings(want)
	assertPaths(t, paths, want)
}

func TestExpander_SimpleTarGz(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "simple.tar.gz")
	writeTarGz(t, p, map[string]string{
		"x.txt":   "foo",
		"y/z.txt": "bar",
	})

	e := &Expander{MaxDepth: 3}
	paths := expandPaths(t, e, p)

	want := []string{p + "::x.txt", p + "::y/z.txt"}
	sort.Strings(want)
	assertPaths(t, paths, want)
}

func TestExpander_NestedZipInZip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "outer.zip")

	innerZip := zipBytes(t, map[string]string{"deep.txt": "deep content"})
	writeZip(t, p, map[string]string{
		"readme.txt": "outer content",
		"inner.zip":  string(innerZip),
	})

	e := &Expander{MaxDepth: 3}
	paths := expandPaths(t, e, p)

	assertContains(t, paths, p+"::readme.txt")
	assertContains(t, paths, p+"::inner.zip")
	assertContains(t, paths, p+"::inner.zip::deep.txt")
}

func TestExpander_NestedTarInZip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "outer.zip")

	innerTar := tarGzBytes(t, map[string]string{"deep.txt": "deep"})
	writeZip(t, p, map[string]string{
		"outer.txt":   "outer",
		"inner.tar.gz": string(innerTar),
	})

	e := &Expander{MaxDepth: 3}
	paths := expandPaths(t, e, p)

	assertContains(t, paths, p+"::outer.txt")
	assertContains(t, paths, p+"::inner.tar.gz")
	assertContains(t, paths, p+"::inner.tar.gz::deep.txt")
}

func TestExpander_NestedZipInTar(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "outer.tar.gz")

	innerZip := zipBytes(t, map[string]string{"deep.txt": "deep"})
	writeTarGz(t, p, map[string]string{
		"outer.txt": "outer",
		"inner.zip": string(innerZip),
	})

	e := &Expander{MaxDepth: 3}
	paths := expandPaths(t, e, p)

	assertContains(t, paths, p+"::outer.txt")
	assertContains(t, paths, p+"::inner.zip")
	assertContains(t, paths, p+"::inner.zip::deep.txt")
}

func TestExpander_TripleNested(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "triple.zip")

	// deepest.zip contains deepest.txt
	deepestZip := zipBytes(t, map[string]string{"deepest.txt": "d"})
	// deeper.zip contains deepest.zip
	deeperZip := zipBytes(t, map[string]string{"deepest.zip": string(deepestZip)})
	// triple.zip contains deeper.zip
	writeZip(t, p, map[string]string{"deeper.zip": string(deeperZip)})

	// With MaxDepth=3, all three levels should be reachable.
	e := &Expander{MaxDepth: 3}
	paths := expandPaths(t, e, p)
	assertContains(t, paths, p+"::deeper.zip")
	assertContains(t, paths, p+"::deeper.zip::deepest.zip")
	assertContains(t, paths, p+"::deeper.zip::deepest.zip::deepest.txt")
}

func TestExpander_DepthLimit(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "triple.zip")

	deepestZip := zipBytes(t, map[string]string{"deepest.txt": "d"})
	deeperZip := zipBytes(t, map[string]string{"deepest.zip": string(deepestZip)})
	writeZip(t, p, map[string]string{"deeper.zip": string(deeperZip)})

	// With MaxDepth=2, the third-level content should NOT be expanded.
	e := &Expander{MaxDepth: 2}
	paths := expandPaths(t, e, p)
	assertContains(t, paths, p+"::deeper.zip")
	assertContains(t, paths, p+"::deeper.zip::deepest.zip")
	// deepest.txt should NOT appear (would require depth 3)
	for _, path := range paths {
		if strings.HasSuffix(path, "::deepest.txt") {
			t.Errorf("depth limit not respected: found %q at depth 3", path)
		}
	}
}

func TestExpander_DebPackage(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "simple.deb")

	data := debBytes(t, map[string]string{
		"usr/bin/hello": "#!/bin/sh\necho hello",
		"etc/config":    "setting=1",
	})
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}

	e := &Expander{MaxDepth: 3}
	paths := expandPaths(t, e, p)

	assertContains(t, paths, p+"::usr/bin/hello")
	assertContains(t, paths, p+"::etc/config")
}

func TestExpander_PhysicalPathAlwaysRootArchive(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "outer.zip")

	innerZip := zipBytes(t, map[string]string{"deep.txt": "d"})
	writeZip(t, p, map[string]string{"inner.zip": string(innerZip)})

	e := &Expander{MaxDepth: 3}
	mtime := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := e.ExpandFile(p, mtime, func(rec index.FileRecord) error {
		if rec.PhysicalPath != p {
			t.Errorf("record %q has PhysicalPath=%q, want %q", rec.VirtualPath, rec.PhysicalPath, p)
		}
		if !rec.IsArchiveMember {
			t.Errorf("record %q: IsArchiveMember=false", rec.VirtualPath)
		}
		return nil
	}); err != nil {
		t.Fatalf("ExpandFile: %v", err)
	}
}

func TestExpander_MalformedArchive(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "bad.zip")
	os.WriteFile(p, []byte("this is not a zip file"), 0o644)

	e := &Expander{MaxDepth: 3}
	mtime := time.Now()
	err := e.ExpandFile(p, mtime, func(rec index.FileRecord) error { return nil })
	if err == nil {
		t.Error("expected error for malformed archive, got nil")
	}
}

func TestExpander_EmptyArchive(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "empty.zip")
	writeZip(t, p, map[string]string{})

	e := &Expander{MaxDepth: 3}
	paths := expandPaths(t, e, p)
	if len(paths) != 0 {
		t.Errorf("expected 0 paths for empty archive, got %v", paths)
	}
}

func TestExpander_MemberSizesArePositive(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sized.zip")
	writeZip(t, p, map[string]string{"file.txt": "hello world"})

	e := &Expander{MaxDepth: 1}
	mtime := time.Now()
	e.ExpandFile(p, mtime, func(rec index.FileRecord) error {
		if rec.Size < 0 {
			t.Errorf("record %q has negative Size=%d", rec.VirtualPath, rec.Size)
		}
		return nil
	})
}

// ---- assertion helpers -------------------------------------------------------

func assertPaths(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("got %d paths, want %d\ngot:  %v\nwant: %v", len(got), len(want), got, want)
		return
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("paths[%d]: got %q, want %q", i, got[i], want[i])
		}
	}
}

func assertContains(t *testing.T, paths []string, target string) {
	t.Helper()
	for _, p := range paths {
		if p == target {
			return
		}
	}
	t.Errorf("path %q not found in:\n%s", target, strings.Join(paths, "\n"))
}

// ---- io helpers used by archive.go (io.ReadAll alternative) ------------------

func readAll(r io.Reader, limit int64) ([]byte, error) {
	return io.ReadAll(io.LimitReader(r, limit))
}
