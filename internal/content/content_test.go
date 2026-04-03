package content

import (
	"strings"
	"testing"
)

func TestIndex_IndexAndSearch(t *testing.T) {
	idx, err := NewMemory()
	if err != nil {
		t.Fatalf("NewMemory: %v", err)
	}
	defer idx.Close()

	docs := map[string]string{
		"/home/user/report.txt": "quarterly revenue figures show strong growth",
		"/home/user/notes.txt":  "meeting notes about the project deadline",
		"/home/user/readme.txt": "installation instructions for the software",
	}
	for id, text := range docs {
		if err := idx.IndexDoc(id, text); err != nil {
			t.Fatalf("IndexDoc %q: %v", id, err)
		}
	}

	results, err := idx.Search("revenue", false, 1, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) == 0 {
		t.Fatal("expected at least one result for 'revenue', got none")
	}
	if results[0].VirtualPath != "/home/user/report.txt" {
		t.Errorf("got VirtualPath=%q, want /home/user/report.txt", results[0].VirtualPath)
	}
}

func TestIndex_FuzzySearch(t *testing.T) {
	idx, err := NewMemory()
	if err != nil {
		t.Fatalf("NewMemory: %v", err)
	}
	defer idx.Close()

	if err := idx.IndexDoc("/file.txt", "the quarterly revenue report"); err != nil {
		t.Fatal(err)
	}

	// "revnue" is one edit away from "revenue"
	results, err := idx.Search("revnue", false, 1, 10)
	if err != nil {
		t.Fatalf("Search fuzzy: %v", err)
	}
	if len(results) == 0 {
		t.Error("expected fuzzy match for 'revnue' -> 'revenue', got none")
	}
}

func TestIndex_ExactSearch_NoFuzzy(t *testing.T) {
	idx, err := NewMemory()
	if err != nil {
		t.Fatalf("NewMemory: %v", err)
	}
	defer idx.Close()

	if err := idx.IndexDoc("/file.txt", "the quarterly revenue report"); err != nil {
		t.Fatal(err)
	}

	// fuzzy=0 should not match a typo
	results, err := idx.Search("revnue", false, 0, 10)
	if err != nil {
		t.Fatalf("Search exact: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("expected no results for exact 'revnue' (typo), got %d", len(results))
	}
}

func TestIndex_DeleteDoc(t *testing.T) {
	idx, err := NewMemory()
	if err != nil {
		t.Fatalf("NewMemory: %v", err)
	}
	defer idx.Close()

	if err := idx.IndexDoc("/keep.txt", "important information"); err != nil {
		t.Fatal(err)
	}
	if err := idx.IndexDoc("/delete.txt", "important information"); err != nil {
		t.Fatal(err)
	}

	if err := idx.DeleteDoc("/delete.txt"); err != nil {
		t.Fatalf("DeleteDoc: %v", err)
	}

	results, err := idx.Search("important", false, 1, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	for _, r := range results {
		if r.VirtualPath == "/delete.txt" {
			t.Error("deleted doc still appears in search results")
		}
	}
	found := false
	for _, r := range results {
		if r.VirtualPath == "/keep.txt" {
			found = true
		}
	}
	if !found {
		t.Error("kept doc not found in results after deleting another")
	}
}

func TestIndex_MultiWordSearch(t *testing.T) {
	idx, err := NewMemory()
	if err != nil {
		t.Fatalf("NewMemory: %v", err)
	}
	defer idx.Close()

	if err := idx.IndexDoc("/doc1.txt", "the project deadline is next week"); err != nil {
		t.Fatal(err)
	}
	if err := idx.IndexDoc("/doc2.txt", "revenue targets were revised upward"); err != nil {
		t.Fatal(err)
	}

	results, err := idx.Search("project deadline", false, 1, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) == 0 {
		t.Fatal("expected result for 'project deadline'")
	}
	if results[0].VirtualPath != "/doc1.txt" {
		t.Errorf("expected /doc1.txt as top result, got %q", results[0].VirtualPath)
	}
}

func TestIndex_SnippetPresent(t *testing.T) {
	idx, err := NewMemory()
	if err != nil {
		t.Fatalf("NewMemory: %v", err)
	}
	defer idx.Close()

	if err := idx.IndexDoc("/doc.txt", "the quarterly revenue figures show a strong increase"); err != nil {
		t.Fatal(err)
	}

	results, err := idx.Search("revenue", false, 1, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) == 0 {
		t.Fatal("expected results")
	}
	for _, s := range results[0].Snippets {
		if strings.TrimSpace(s) == "" {
			t.Error("got empty snippet string")
		}
	}
}

func TestIndex_CaseSensitive(t *testing.T) {
	idx, err := NewMemory()
	if err != nil {
		t.Fatalf("NewMemory: %v", err)
	}
	defer idx.Close()

	if err := idx.IndexDoc("/file.txt", "quarterly Revenue figures"); err != nil {
		t.Fatal(err)
	}

	// Exact case matches.
	results, err := idx.Search("Revenue", false, 0, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) == 0 {
		t.Error("expected match for 'Revenue' (exact case), got none")
	}

	// Wrong case must not match in case-sensitive mode.
	results, err = idx.Search("revenue", false, 0, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("expected no results for 'revenue' (wrong case), got %d", len(results))
	}
}

func TestIndex_CaseInsensitive(t *testing.T) {
	idx, err := NewMemory()
	if err != nil {
		t.Fatalf("NewMemory: %v", err)
	}
	defer idx.Close()

	if err := idx.IndexDoc("/file.txt", "quarterly Revenue figures"); err != nil {
		t.Fatal(err)
	}

	// Lowercase query must match mixed-case content when caseInsensitive=true.
	results, err := idx.Search("revenue", true, 0, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) == 0 {
		t.Error("expected case-insensitive match for 'revenue' -> 'Revenue', got none")
	}

	// Uppercase query must also match.
	results, err = idx.Search("REVENUE", true, 0, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) == 0 {
		t.Error("expected case-insensitive match for 'REVENUE' -> 'Revenue', got none")
	}
}

func TestIndex_EmptySearch(t *testing.T) {
	idx, err := NewMemory()
	if err != nil {
		t.Fatalf("NewMemory: %v", err)
	}
	defer idx.Close()

	results, err := idx.Search("anything", false, 1, 10)
	if err != nil {
		t.Fatalf("Search on empty index: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("expected 0 results on empty index, got %d", len(results))
	}
}

func TestIndex_MaxResults(t *testing.T) {
	idx, err := NewMemory()
	if err != nil {
		t.Fatalf("NewMemory: %v", err)
	}
	defer idx.Close()

	for i := 0; i < 20; i++ {
		id := "/file%d.txt"
		if err := idx.IndexDoc(id, "common word here"); err != nil {
			t.Fatal(err)
		}
	}

	results, err := idx.Search("common", false, 1, 5)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) > 5 {
		t.Errorf("expected at most 5 results, got %d", len(results))
	}
}

func TestDefaultBlevePath(t *testing.T) {
	path, err := DefaultBlevePath()
	if err != nil {
		t.Fatalf("DefaultBlevePath: %v", err)
	}
	if path == "" {
		t.Error("expected non-empty path")
	}
	if !strings.HasSuffix(path, "dfind.bleve") {
		t.Errorf("expected path ending in dfind.bleve, got %q", path)
	}
}
