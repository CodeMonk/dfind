package db

import (
	"path/filepath"
	"testing"
)

func TestOpen_CreatesSchema(t *testing.T) {
	dir := t.TempDir()
	d, err := Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()

	// Verify the files table exists
	var name string
	err = d.DB.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='files'`).Scan(&name)
	if err != nil {
		t.Fatalf("files table not found: %v", err)
	}

	// Verify the trigram FTS table exists
	err = d.DB.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='files_trgm'`).Scan(&name)
	if err != nil {
		t.Fatalf("files_trgm table not found: %v", err)
	}
}

func TestOpen_Idempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")

	d1, err := Open(path)
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	d1.Close()

	d2, err := Open(path)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	d2.Close()
}

func TestOpen_WALMode(t *testing.T) {
	dir := t.TempDir()
	d, err := Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()

	var mode string
	if err := d.DB.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, want %q", mode, "wal")
	}
}

func TestOpen_InMemory(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open :memory:: %v", err)
	}
	defer d.Close()

	var name string
	err = d.DB.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='files'`).Scan(&name)
	if err != nil {
		t.Fatalf("files table not found in :memory: db: %v", err)
	}
}

func TestOpen_RegexpFunction(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()

	var result int
	err = d.DB.QueryRow(`SELECT 'hello_world' REGEXP '^hello'`).Scan(&result)
	if err != nil {
		t.Fatalf("REGEXP query: %v", err)
	}
	if result != 1 {
		t.Errorf("REGEXP result = %d, want 1", result)
	}

	err = d.DB.QueryRow(`SELECT 'hello_world' REGEXP '^world'`).Scan(&result)
	if err != nil {
		t.Fatalf("REGEXP query: %v", err)
	}
	if result != 0 {
		t.Errorf("REGEXP non-match result = %d, want 0", result)
	}
}

func TestOpen_RegexpInvalidPattern(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()

	var result int
	err = d.DB.QueryRow(`SELECT 'hello' REGEXP '['`).Scan(&result)
	if err == nil {
		t.Error("expected error for invalid regexp, got nil")
	}
}

func TestDefaultDBPath(t *testing.T) {
	path, err := DefaultDBPath()
	if err != nil {
		t.Fatalf("DefaultDBPath: %v", err)
	}
	if path == "" {
		t.Error("DefaultDBPath returned empty string")
	}
}
