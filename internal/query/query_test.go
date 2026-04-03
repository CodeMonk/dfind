package query

import (
	"fmt"
	"testing"
	"time"

	"github.com/dave/dfind/internal/db"
	"github.com/dave/dfind/internal/index"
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

func seedFile(t *testing.T, d *db.DB, virtualPath string) {
	t.Helper()
	ix := index.New(d)
	if err := ix.Upsert(index.FileRecord{
		VirtualPath:  virtualPath,
		PhysicalPath: virtualPath,
		Size:         100,
		ModTime:      time.Now(),
	}); err != nil {
		t.Fatalf("seed %q: %v", virtualPath, err)
	}
	if err := ix.Flush(); err != nil {
		t.Fatalf("seed flush %q: %v", virtualPath, err)
	}
}

func TestSearch_SubstringMatch(t *testing.T) {
	d := openTestDB(t)
	seedFile(t, d, "/home/dave/documents/report.pdf")
	seedFile(t, d, "/home/dave/photos/holiday.jpg")
	seedFile(t, d, "/tmp/report_draft.txt")

	results, err := Search(d, Query{Pattern: "report", Mode: ModeSubstring, MaxResults: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 2 {
		t.Errorf("got %d results, want 2: %v", len(results), results)
	}
}

func TestSearch_SubstringNoMatch(t *testing.T) {
	d := openTestDB(t)
	seedFile(t, d, "/home/dave/notes.txt")

	results, err := Search(d, Query{Pattern: "xyz_nonexistent", Mode: ModeSubstring, MaxResults: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("got %d results, want 0", len(results))
	}
}

func TestSearch_GlobMatch(t *testing.T) {
	d := openTestDB(t)
	seedFile(t, d, "/home/dave/main.go")
	seedFile(t, d, "/home/dave/main_test.go")
	seedFile(t, d, "/home/dave/readme.md")

	results, err := Search(d, Query{Pattern: "*.go", Mode: ModeGlob, MaxResults: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 2 {
		t.Errorf("got %d results, want 2: %v", len(results), results)
	}
}

func TestSearch_RegexpMatch(t *testing.T) {
	d := openTestDB(t)
	seedFile(t, d, "/home/dave/foo_test.go")
	seedFile(t, d, "/home/dave/bar_test.go")
	seedFile(t, d, "/home/dave/main.go")

	results, err := Search(d, Query{Pattern: `_test\.go$`, Mode: ModeRegexp, MaxResults: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 2 {
		t.Errorf("got %d results, want 2: %v", len(results), results)
	}
}

func TestSearch_RegexpInvalidPattern(t *testing.T) {
	d := openTestDB(t)
	_, err := Search(d, Query{Pattern: `[invalid`, Mode: ModeRegexp, MaxResults: 10})
	if err == nil {
		t.Error("expected error for invalid regexp pattern, got nil")
	}
}

func TestSearch_MaxResults(t *testing.T) {
	d := openTestDB(t)
	ix := index.New(d)
	for i := range 20 {
		rec := index.FileRecord{
			VirtualPath:  fmt.Sprintf("/home/dave/f%02d.txt", i),
			PhysicalPath: fmt.Sprintf("/home/dave/f%02d.txt", i),
			Size:         1,
			ModTime:      time.Now(),
		}
		if err := ix.Upsert(rec); err != nil {
			t.Fatal(err)
		}
	}
	if err := ix.Flush(); err != nil {
		t.Fatal(err)
	}

	results, err := Search(d, Query{Pattern: ".txt", Mode: ModeSubstring, MaxResults: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 5 {
		t.Errorf("got %d results, want 5", len(results))
	}
}

func TestSearch_CaseSensitive_Default(t *testing.T) {
	d := openTestDB(t)
	seedFile(t, d, "/home/dave/report.pdf")

	// Without -i, uppercase pattern must NOT match lowercase path
	results, err := Search(d, Query{Pattern: "REPORT", Mode: ModeSubstring, MaxResults: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("case-sensitive: got %d results, want 0", len(results))
	}
}

func TestSearch_CaseInsensitive_Substring(t *testing.T) {
	d := openTestDB(t)
	seedFile(t, d, "/home/dave/report.pdf")
	seedFile(t, d, "/home/dave/REPORT.go")
	seedFile(t, d, "/home/dave/holiday.jpg")

	results, err := Search(d, Query{Pattern: "Report", Mode: ModeSubstring, MaxResults: 10, CaseInsensitive: true})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 2 {
		t.Errorf("got %d results, want 2: %v", len(results), results)
	}
}

func TestSearch_CaseInsensitive_Glob(t *testing.T) {
	d := openTestDB(t)
	seedFile(t, d, "/home/dave/photo.PDF")
	seedFile(t, d, "/home/dave/notes.pdf")
	seedFile(t, d, "/home/dave/main.go")

	results, err := Search(d, Query{Pattern: "*.pdf", Mode: ModeGlob, MaxResults: 10, CaseInsensitive: true})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 2 {
		t.Errorf("got %d results, want 2: %v", len(results), results)
	}
}

func TestSearch_CaseInsensitive_Regexp(t *testing.T) {
	d := openTestDB(t)
	seedFile(t, d, "/home/dave/report.pdf")
	seedFile(t, d, "/home/dave/REPORT.go")
	seedFile(t, d, "/home/dave/holiday.jpg")

	// Pattern has no (?i) — case-insensitive flag should apply it automatically
	results, err := Search(d, Query{Pattern: `report`, Mode: ModeRegexp, MaxResults: 10, CaseInsensitive: true})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 2 {
		t.Errorf("got %d results, want 2: %v", len(results), results)
	}
}

func TestSearch_CaseInsensitive_Regexp_AlreadyFlagged(t *testing.T) {
	d := openTestDB(t)
	seedFile(t, d, "/home/dave/report.pdf")

	// Pattern already has (?i) — should not be doubled
	results, err := Search(d, Query{Pattern: `(?i)report`, Mode: ModeRegexp, MaxResults: 10, CaseInsensitive: true})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 {
		t.Errorf("got %d results, want 1: %v", len(results), results)
	}
}

func TestResult_Fields(t *testing.T) {
	d := openTestDB(t)
	now := time.Date(2024, 1, 15, 12, 0, 0, 0, time.UTC)
	ix := index.New(d)
	rec := index.FileRecord{
		VirtualPath:  "/home/dave/doc.pdf",
		PhysicalPath: "/home/dave/doc.pdf",
		Size:         4096,
		ModTime:      now,
	}
	if err := ix.Upsert(rec); err != nil {
		t.Fatal(err)
	}
	if err := ix.Flush(); err != nil {
		t.Fatal(err)
	}

	results, err := Search(d, Query{Pattern: "doc.pdf", Mode: ModeSubstring, MaxResults: 1})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1", len(results))
	}
	r := results[0]
	if r.VirtualPath != "/home/dave/doc.pdf" {
		t.Errorf("VirtualPath = %q", r.VirtualPath)
	}
	if r.PhysicalPath != "/home/dave/doc.pdf" {
		t.Errorf("PhysicalPath = %q", r.PhysicalPath)
	}
	if r.Size != 4096 {
		t.Errorf("Size = %d", r.Size)
	}
}

func TestSearch_CaseSensitive_ArchiveMember(t *testing.T) {
	d := openTestDB(t)
	// Archive member with mixed case
	seedFile(t, d, "/home/dave/archive.zip::inner/Report.PDF")
	seedFile(t, d, "/home/dave/archive.zip::inner/notes.txt")

	// Wrong case must NOT match
	results, err := Search(d, Query{Pattern: "report.pdf", Mode: ModeSubstring, MaxResults: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("case-sensitive: 'report.pdf' matched %d results, want 0 (path has 'Report.PDF'): %v", len(results), results)
	}

	// Correct case must match
	results, err = Search(d, Query{Pattern: "Report.PDF", Mode: ModeSubstring, MaxResults: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 {
		t.Errorf("case-sensitive: 'Report.PDF' got %d results, want 1", len(results))
	}
}

func TestSearch_CaseSensitive_ArchiveMember_Glob(t *testing.T) {
	d := openTestDB(t)
	seedFile(t, d, "/home/dave/archive.zip::inner/Report.PDF")
	seedFile(t, d, "/home/dave/archive.zip::inner/notes.txt")

	// Wrong case must NOT match
	results, err := Search(d, Query{Pattern: "*.pdf", Mode: ModeGlob, MaxResults: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("glob case-sensitive: '*.pdf' matched %d results, want 0 (extension is .PDF): %v", len(results), results)
	}

	// Correct case must match
	results, err = Search(d, Query{Pattern: "*.PDF", Mode: ModeGlob, MaxResults: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 {
		t.Errorf("glob case-sensitive: '*.PDF' got %d results, want 1", len(results))
	}
}

func TestSearch_CaseSensitive_ArchiveMember_Regexp(t *testing.T) {
	d := openTestDB(t)
	seedFile(t, d, "/home/dave/archive.zip::inner/Report.PDF")

	// Wrong case must NOT match
	results, err := Search(d, Query{Pattern: `report\.pdf$`, Mode: ModeRegexp, MaxResults: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("regexp case-sensitive: 'report\\.pdf$' matched %d results, want 0: %v", len(results), results)
	}

	// Correct case must match
	results, err = Search(d, Query{Pattern: `Report\.PDF$`, Mode: ModeRegexp, MaxResults: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 {
		t.Errorf("regexp case-sensitive: 'Report\\.PDF$' got %d results, want 1", len(results))
	}
}
