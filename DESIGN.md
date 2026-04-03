# dfind — Design Document

## Overview

dfind is a fast file-finding system consisting of two binaries:

- **dscan** — walks the filesystem (and optionally file archives) and builds/updates a SQLite filename index and a Bleve full-text content index
- **dfind** — queries the indices to find files by name pattern or file content

Written in Go, developed with TDD.

---

## Architecture

```
github.com/dave/dfind
├── cmd/
│   ├── dscan/main.go          scanner binary
│   └── dfind/main.go          client binary
├── internal/
│   ├── db/                    SQLite open/close, schema migrations, REGEXP UDF
│   ├── index/                 FileRecord type, Indexer (upsert/prune)
│   ├── scanner/               Walker interface, FSWalker, Expander (Phase 2)
│   ├── query/                 SQL builder, Result type, filename search modes
│   ├── extractor/             file content extraction (Phase 3)
│   ├── content/               Bleve index open/write/search (Phase 3)
│   └── testutil/              shared test helpers
└── testdata/fixtures/         small archives and text files for integration tests
```

Both binaries share the `internal/` packages. Neither binary is importable by external code.

---

## Storage

### SQLite — filename index

**Engine:** `modernc.org/sqlite` (pure Go — no CGo, cross-compiles cleanly to Windows from Linux/WSL2).

**Default location:**
- Linux/macOS: `~/.config/dfind/dfind.db`
- Windows: `%APPDATA%\dfind\dfind.db`
- Override with `-db` flag on either binary.

**Key properties:**
- WAL journal mode — dscan can write while dfind reads concurrently
- Trigram FTS5 virtual table on `virtual_path` — O(matched) substring search, not O(total rows)
- Incremental rescan via `indexed_at` nanosecond timestamp — stale rows pruned after each walk

#### Schema

```sql
PRAGMA journal_mode = WAL;

CREATE TABLE IF NOT EXISTS files (
    id                INTEGER PRIMARY KEY,
    virtual_path      TEXT    NOT NULL UNIQUE,
    physical_path     TEXT    NOT NULL,
    is_archive_member INTEGER NOT NULL DEFAULT 0,
    archive_path      TEXT,
    size              INTEGER NOT NULL DEFAULT 0,
    mod_time          INTEGER NOT NULL DEFAULT 0, -- Unix nanoseconds
    indexed_at        INTEGER NOT NULL             -- Unix nanoseconds, for stale pruning
);

CREATE INDEX IF NOT EXISTS idx_files_physical ON files(physical_path);
CREATE INDEX IF NOT EXISTS idx_files_mod_time  ON files(mod_time);

-- Trigram index: enables fast LIKE '%substring%' without full table scan
CREATE VIRTUAL TABLE IF NOT EXISTS files_trgm USING fts5(
    vp,
    tokenize = 'trigram case_sensitive 1'
);
```

### Bleve — content index

**Engine:** `github.com/blevesearch/bleve/v2` (pure Go, embedded, no daemon).

**Default location:**
- Linux/macOS: `~/.config/dfind/dfind.bleve`
- Windows: `%APPDATA%\dfind\dfind.bleve`
- Location is fixed alongside the SQLite database; use `-db` to change the directory.

**Format:** directory (Bleve's Scorch storage engine writes `.pindex` subdirectories).

**Key properties:**
- True edit-distance fuzzy matching (Levenshtein, fuzziness=1 by default)
- BM25-ranked results with highlighted excerpts
- Document ID = `virtual_path`; deletion by ID when physical file is removed
- Only regular (non-archive) files are content-indexed; archive members are excluded

---

## Key Types

### FileRecord (`internal/index/record.go`)

```go
type FileRecord struct {
    VirtualPath     string
    PhysicalPath    string
    IsArchiveMember bool
    ArchivePath     string    // empty for regular files
    Size            int64
    ModTime         time.Time // mtime of physical file (archive mtime for members)
}
```

Archive member virtual paths use `::` as separator — this sequence is illegal in both POSIX and Windows paths.

### Query (`internal/query/query.go`)

```go
type SearchMode int
const (
    ModeSubstring SearchMode = iota // trigram FTS MATCH (default)
    ModeGlob                        // SQLite GLOB
    ModeRegexp                      // registered REGEXP UDF
)

type Query struct {
    Pattern         string
    Mode            SearchMode
    MaxResults      int
    CaseInsensitive bool
}

type Result struct {
    VirtualPath  string
    PhysicalPath string
    Size         int64
    ModTime      time.Time
}
```

Content search results come from Bleve and use a separate type:

```go
// internal/content package
type ContentResult struct {
    VirtualPath string
    Snippets    []string // highlighted excerpts
    Score       float64  // BM25 rank
}
```

### Walker (`internal/scanner/scanner.go`)

```go
type Walker interface {
    Walk(root string, fn WalkFunc) error
}
type WalkFunc func(path string, d fs.DirEntry, err error) error
```

### Expander (`internal/scanner/archive.go`)

```go
type Expander struct {
    MaxDepth int   // default 3
    MaxBytes int64 // default 256 MB — max nested archive buffered in RAM
}
func (e *Expander) CanExpand(path string) bool
func (e *Expander) ExpandFile(physPath string, archiveMtime time.Time, fn func(index.FileRecord) error) error
```

---

## Content Extraction (`internal/extractor/`)

`Extract(path string) (text string, err error)` dispatches by file extension:

| Format | Method |
|---|---|
| Plain text, source code | read as UTF-8; skip if binary (null-byte check) |
| HTML | `golang.org/x/net/html` — strip tags, collect text nodes |
| EPUB | `archive/zip` + HTML stripping |
| DOCX | `archive/zip` + `encoding/xml`, collect `<w:t>` elements from `word/document.xml` |
| ODT | `archive/zip` + `encoding/xml`, collect text from `content.xml` |
| PDF | `github.com/ledongthuc/pdf` — `pdf.Open` + `GetPlainText` |

Binary detection: if `bytes.IndexByte(data[:min(512,len)], 0) != -1`, the file is skipped.

A content size limit (default 10 MB) caps memory use per file. Files larger than the limit are skipped.

---

## CLI

### dscan

```
dscan [flags]
  -db PATH          path to SQLite database (default: OS config dir)
  -root PATH        directory to scan (required)
  -exclude LIST     comma-separated directory names to skip (default: .git,node_modules)
  -archives         index archive members (default: true)
  -max-depth N      max archive nesting depth (default: 3)
  -content          extract and index file text content in Bleve (default: false)
  -content-limit N  max file size in bytes to content-index (default: 10485760)
  -v                verbose: print each file as indexed
  -h                show help
```

### dfind

```
dfind [flags] PATTERN
  -db PATH          path to SQLite database (default: OS config dir)
  -r                treat PATTERN as a regular expression
  -g                treat PATTERN as a glob
  -i                case-insensitive matching (default: false)
  -n N              max results (default: 100)
  -l                long format: show size and modification time
  -content          search file content (Bleve) instead of paths
  -fuzzy N          fuzzy edit distance for -content search (default: 1)
  -v                verbose: print search metadata
  -h                show help
```

---

## Phases

### Phase 1 — Filename Index & Search *(complete)*
dscan walks directories and stores file paths in SQLite. dfind searches by substring (trigram FTS), glob, or regexp.

### Phase 2 — Archive Expansion *(complete)*
dscan opens zip, tar.gz, tar.bz2, tar.xz, tar.zst, 7z, rar, .deb, .rpm files and indexes their members. Members appear in dfind results as `archive.zip::inner/path`. Nesting up to `max-depth` (default 3) is supported.

### Phase 3 — Content Indexing & Fuzzy Search *(complete)*
dscan extracts text from plain text, HTML, EPUB, DOCX, ODT, and PDF files and indexes it in Bleve. `dfind -content 'search terms'` returns BM25-ranked results with highlighted excerpts. Fuzzy matching (edit distance 1 by default) tolerates typos.

---

## Incremental Rescan

1. Record `session_start = time.Now()` (nanosecond precision) before walking
2. Each file upsert sets `indexed_at = session_start.UnixNano()`
3. After walk: delete rows where `indexed_at < session_start.UnixNano()` and `physical_path LIKE root+'%'` — these are deleted files
4. For archive members: parent archive's `mod_time` is the staleness signal — all members share `physical_path = root_archive`
5. For Bleve: delete doc by `virtual_path` ID when the corresponding SQLite row is pruned

---

## TDD Approach

| Package | Test double |
|---|---|
| `scanner` | `fstest.MapFS` from stdlib |
| `db`, `index` | Real SQLite with `:memory:` path |
| `scanner/archive` | Real archives built in `t.TempDir()` |
| `extractor` | Small fixture files in `t.TempDir()` |
| `content` | `bleve.NewMemOnly(mapping)` |
| CLI integration | `exec.Command` against compiled test binary |

- Same-package `_test.go` files for white-box tests
- `//go:build integration` tag for slow/external tests

---

## Dependencies

| Package | Purpose |
|---|---|
| `modernc.org/sqlite` | Pure-Go SQLite with FTS5 and trigram tokenizer |
| `github.com/mholt/archives` | Phase 2: unified archive reading (zip, tar.*, 7z, rar) |
| `github.com/cavaliergopher/rpm` | Phase 2: RPM header parsing |
| `github.com/cavaliergopher/cpio` | Phase 2: CPIO reader for RPM payloads |
| `github.com/blevesearch/bleve/v2` | Phase 3: embedded full-text search with fuzzy matching |
| `github.com/ledongthuc/pdf` | Phase 3: PDF text extraction |
| `golang.org/x/net/html` | Phase 3: HTML tag stripping |
