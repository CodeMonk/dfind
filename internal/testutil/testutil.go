// Package testutil provides shared helpers for dfind tests.
package testutil

import (
	"fmt"
	"testing"
	"testing/fstest"
	"time"

	"github.com/dave/dfind/internal/db"
	"github.com/dave/dfind/internal/index"
)

// OpenTestDB opens an in-memory SQLite database with all migrations applied.
// The database is automatically closed when the test ends.
func OpenTestDB(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("testutil.OpenTestDB: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// SeedFiles inserts n FileRecords with predictable paths into d.
// Paths follow the pattern /test/file_00001.txt, /test/file_00002.txt, …
func SeedFiles(t *testing.T, d *db.DB, n int) []index.FileRecord {
	t.Helper()
	ix := index.New(d)
	records := make([]index.FileRecord, n)
	for i := range n {
		rec := index.FileRecord{
			VirtualPath:  fmt.Sprintf("/test/file_%05d.txt", i+1),
			PhysicalPath: fmt.Sprintf("/test/file_%05d.txt", i+1),
			Size:         int64(i + 1),
			ModTime:      time.Date(2024, 1, 1, 0, 0, i, 0, time.UTC),
		}
		if err := ix.Upsert(rec); err != nil {
			t.Fatalf("SeedFiles: upsert %d: %v", i, err)
		}
		records[i] = rec
	}
	return records
}

// MakeMapFS builds a fstest.MapFS from a list of file paths.
// Each file gets a small dummy payload.
func MakeMapFS(paths []string) fstest.MapFS {
	m := fstest.MapFS{}
	for _, p := range paths {
		m[p] = &fstest.MapFile{Data: []byte("data:" + p)}
	}
	return m
}
