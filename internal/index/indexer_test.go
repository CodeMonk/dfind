package index

import (
	"fmt"
	"testing"
	"time"

	"github.com/dave/dfind/internal/db"
)

func openTestDB(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open test DB: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func makeRecord(path string) FileRecord {
	return FileRecord{
		VirtualPath:  path,
		PhysicalPath: path,
		Size:         100,
		ModTime:      time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

// upsertFlush upserts and immediately flushes so the record is visible to reads.
func upsertFlush(t *testing.T, ix *Indexer, rec FileRecord) {
	t.Helper()
	if err := ix.Upsert(rec); err != nil {
		t.Fatalf("Upsert %q: %v", rec.VirtualPath, err)
	}
	if err := ix.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
}

func TestUpsert_NewRecord(t *testing.T) {
	d := openTestDB(t)
	ix := New(d)

	rec := makeRecord("/home/dave/file.txt")
	upsertFlush(t, ix, rec)

	var count int
	if err := d.DB.QueryRow(`SELECT COUNT(*) FROM files WHERE virtual_path = ?`, rec.VirtualPath).Scan(&count); err != nil {
		t.Fatalf("query: %v", err)
	}
	if count != 1 {
		t.Errorf("count = %d, want 1", count)
	}
}

func TestUpsert_UpdatesOnChange(t *testing.T) {
	d := openTestDB(t)
	ix := New(d)

	rec := makeRecord("/home/dave/file.txt")
	upsertFlush(t, ix, rec)

	rec.ModTime = time.Date(2024, 6, 1, 0, 0, 0, 0, time.UTC)
	rec.Size = 200
	upsertFlush(t, ix, rec)

	var size int64
	if err := d.DB.QueryRow(`SELECT size FROM files WHERE virtual_path = ?`, rec.VirtualPath).Scan(&size); err != nil {
		t.Fatalf("query: %v", err)
	}
	if size != 200 {
		t.Errorf("size = %d, want 200", size)
	}
}

func TestUpsert_MultipleDifferentPaths(t *testing.T) {
	d := openTestDB(t)
	ix := New(d)

	paths := []string{"/a.txt", "/b.txt", "/c.txt"}
	for _, p := range paths {
		if err := ix.Upsert(makeRecord(p)); err != nil {
			t.Fatalf("Upsert %q: %v", p, err)
		}
	}
	if err := ix.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	var count int
	if err := d.DB.QueryRow(`SELECT COUNT(*) FROM files`).Scan(&count); err != nil {
		t.Fatalf("query: %v", err)
	}
	if count != 3 {
		t.Errorf("count = %d, want 3", count)
	}
}

func TestUpsert_ArchiveMember(t *testing.T) {
	d := openTestDB(t)
	ix := New(d)

	rec := FileRecord{
		VirtualPath:     "/home/dave/docs.zip::readme.txt",
		PhysicalPath:    "/home/dave/docs.zip",
		IsArchiveMember: true,
		ArchivePath:     "/home/dave/docs.zip",
		Size:            512,
		ModTime:         time.Now(),
	}
	upsertFlush(t, ix, rec)

	var isArchive int
	if err := d.DB.QueryRow(`SELECT is_archive_member FROM files WHERE virtual_path = ?`, rec.VirtualPath).Scan(&isArchive); err != nil {
		t.Fatalf("query: %v", err)
	}
	if isArchive != 1 {
		t.Errorf("is_archive_member = %d, want 1", isArchive)
	}
}

func TestPruneStale(t *testing.T) {
	d := openTestDB(t)
	ix := New(d)

	// Insert records under /root/
	for _, p := range []string{"/root/a.txt", "/root/b.txt", "/root/sub/c.txt"} {
		if err := ix.Upsert(makeRecord(p)); err != nil {
			t.Fatalf("Upsert %q: %v", p, err)
		}
	}
	// Insert a record outside /root/ that should survive pruning
	if err := ix.Upsert(makeRecord("/other/d.txt")); err != nil {
		t.Fatalf("Upsert /other/d.txt: %v", err)
	}
	if err := ix.Flush(); err != nil {
		t.Fatalf("Flush initial: %v", err)
	}

	// Begin a session and only upsert /root/a.txt — b.txt and c.txt are "gone"
	sessionStart := ix.BeginSession()

	upsertFlush(t, ix, makeRecord("/root/a.txt"))

	if err := ix.PruneStale("/root/", sessionStart); err != nil {
		t.Fatalf("PruneStale: %v", err)
	}

	rows := []struct {
		path    string
		wantHit bool
	}{
		{"/root/a.txt", true},
		{"/root/b.txt", false},
		{"/root/sub/c.txt", false},
		{"/other/d.txt", true},
	}
	for _, row := range rows {
		var count int
		d.DB.QueryRow(`SELECT COUNT(*) FROM files WHERE virtual_path = ?`, row.path).Scan(&count)
		if row.wantHit && count == 0 {
			t.Errorf("%q: expected to survive prune, but was deleted", row.path)
		}
		if !row.wantHit && count > 0 {
			t.Errorf("%q: expected to be pruned, but still exists", row.path)
		}
	}
}

func TestBatchUpsert_Performance(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping performance test in short mode")
	}

	d := openTestDB(t)
	ix := New(d)

	const n = 100_000
	for i := range n {
		rec := makeRecord(fmt.Sprintf("/home/dave/file_%d.txt", i))
		if err := ix.Upsert(rec); err != nil {
			t.Fatalf("Upsert %d: %v", i, err)
		}
	}
	if err := ix.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	var count int
	if err := d.DB.QueryRow(`SELECT COUNT(*) FROM files`).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != n {
		t.Errorf("count = %d, want %d", count, n)
	}
}
