# dfind

A fast file-finding tool that indexes your filesystem into a SQLite database so searches are instant, even across millions of files.

dfind consists of two programs:

- **`dscan`** — scans a directory tree and builds/updates the index
- **`dfind`** — queries the index to find files by name pattern

## Features

- Substring, glob, and regular expression search
- Trigram-indexed paths for fast substring matching at scale
- Incremental rescans — only changed files are re-indexed
- Single-file SQLite database, no daemon required
- Pure Go — no CGo, cross-compiles cleanly to Windows and Linux
- Phase 2 *(planned)*: index files inside zip, tar, 7z, rar archives
- Phase 3 *(planned)*: full-text fuzzy search inside file contents

## Installation

Requires Go 1.22 or later.

```sh
git clone https://github.com/dave/dfind
cd dfind
go install ./cmd/dscan ./cmd/dfind
```

Or build binaries directly into the current directory:

```sh
go build -o dscan ./cmd/dscan
go build -o dfind ./cmd/dfind
```

## Quick Start

**1. Scan a directory:**

```sh
dscan -root /home/dave
```

**2. Search for files:**

```sh
dfind report           # files with "report" anywhere in the path
dfind -g '*.go'        # glob: all .go files
dfind -r '_test\.go$'  # regexp: test files
dfind -l invoice       # long format: show size and modification time
```

## Usage

### dscan

```
dscan [flags]

  -root     Directory to scan (required)
  -db       Path to database file (default: see below)
  -exclude  Comma-separated directory names to skip
            (default: ".git,node_modules")
```

Run `dscan` periodically via cron or Task Scheduler to keep the index current.

**Example cron entry** (rescan home directory every hour):

```
0 * * * * dscan -root /home/dave -exclude .git,node_modules,vendor
```

### dfind

```
dfind [flags] PATTERN

  -db  Path to database file (default: see below)
  -r   Treat PATTERN as a regular expression
  -g   Treat PATTERN as a glob (e.g. *.pdf)
  -n   Maximum number of results (default: 100)
  -l   Long format: show size and modification time
```

Without `-r` or `-g`, `dfind` does a substring search on the full file path.

## Default Database Location

| Platform | Default path |
|---|---|
| Linux / macOS | `~/.config/dfind/dfind.db` |
| Windows | `%APPDATA%\dfind\dfind.db` |

Override with the `-db` flag on either command.

## Search Modes

| Mode | Flag | Example | Matches |
|---|---|---|---|
| Substring | *(default)* | `dfind report` | any path containing `report` |
| Glob | `-g` | `dfind -g '*.pdf'` | paths matching the glob pattern |
| Regexp | `-r` | `dfind -r '2024.*\.pdf$'` | paths matching the regular expression |

Substring search uses a trigram FTS5 index for O(results) performance regardless of database size. Glob and regexp run against the full index using SQLite's native operators.

## Development

### Running Tests

```sh
# Fast: skip the 100k-record performance test
go test ./... -short

# Full suite including performance test
go test ./...
```

### Project Layout

```
cmd/
  dscan/        scanner binary
  dfind/        client binary
internal/
  db/           SQLite open, schema, migrations, REGEXP function
  index/        FileRecord type, Indexer (upsert, batch, prune)
  scanner/      Walker interface and FSWalker implementation
  query/        Search query builder (substring, glob, regexp)
  testutil/     Shared test helpers
testdata/
  fixtures/     Small archives and files for integration tests
DESIGN.md       Architecture and implementation plan
```

### Architecture Notes

- All database access goes through `internal/db.DB` which applies WAL mode, schema migrations, and registers the `REGEXP` SQLite function
- The `Indexer` batches writes into 1000-record transactions; call `Flush()` after the last `Upsert` to commit
- The `Walker` interface is satisfied by both `FSWalker` (production, uses `os.DirFS`) and `fstest.MapFS` (tests), so no filesystem access is needed in unit tests
- Virtual paths use `::` as a separator for archive members (`archive.zip::inner/file.txt`) — this sequence is illegal in both POSIX and Windows paths

## Roadmap

**Phase 2 — Archive Expansion**

`dscan` will open zip, tar.gz, tar.bz2, tar.xz, 7z, and rar files and index their contents as virtual paths. `dfind` results will show `archive.zip::inner/path`.

**Phase 3 — Content Search**

`dscan` will extract and index file contents (plain text, source code, optionally PDF and Office documents). `dfind -content 'search terms'` will return BM25-ranked results with highlighted excerpts, powered by SQLite FTS5.

## License

MIT
