# dfind — specification

## What is dfind?

dfind is a fast file-finding tool that maintains indices of your filesystem so searches are instant even across millions of files. It can find files by name pattern, look inside archive and package files to find nested content, and search the text content of documents and source files.

## Programs

**dscan** — walks a directory tree and builds or updates the index databases.  
Run it on a schedule (cron, Task Scheduler) to keep the indices current.

**dfind** — queries the indices and prints matching paths to stdout.

## Language and development

- Written in Go
- Developed with TDD (tests written before implementation)
- Pure Go — no CGo, cross-compiles to Windows and Linux

## Storage

dfind uses two stores, both stored alongside each other:

| Store | Format | Purpose |
|---|---|---|
| SQLite database | single file (`dfind.db`) | filename index — fast path search |
| Bleve index | directory (`dfind.bleve`) | content index — full-text fuzzy search |

**Default locations:**

| Platform | Default directory |
|---|---|
| Linux / macOS | `~/.config/dfind/` |
| Windows | `%APPDATA%\dfind\` |

Override the SQLite path with `-db`. The Bleve index always lives alongside it in the same directory.

## dscan flags

| Flag | Default | Description |
|---|---|---|
| `-root PATH` | *(required)* | Directory to scan |
| `-db PATH` | OS config dir | Path to SQLite database file |
| `-exclude LIST` | `.git,node_modules` | Comma-separated directory names to skip |
| `-archives` | true | Index contents of archives and packages |
| `-max-depth N` | 3 | Maximum archive-in-archive nesting depth |
| `-content` | false | Extract and index file text content |
| `-content-limit N` | 10485760 | Max file size in bytes to content-index (default 10 MB) |
| `-v` | false | Verbose: print each file and member as it is indexed |
| `-h` | — | Show help and exit |

## dfind flags

| Flag | Default | Description |
|---|---|---|
| `PATTERN` | *(required)* | The pattern to search for |
| `-r` | false | Treat PATTERN as a regular expression |
| `-g` | false | Treat PATTERN as a glob (e.g. `*.go`) |
| `-i` | false | Case-insensitive matching (works with all path search modes) |
| `-n N` | 100 | Maximum number of results |
| `-l` | false | Long format: show size and modification time |
| `-content` | false | Search file content (Bleve) instead of file paths |
| `-fuzzy N` | 1 | Edit distance for `-content` fuzzy matching (0 = exact) |
| `-db PATH` | OS config dir | Path to SQLite database file |
| `-v` | false | Verbose: print search metadata before results |
| `-h` | — | Show help and exit |

## Search modes

### Path search (default)

Searches file paths stored in the SQLite filename index.

| Mode | Flag | Example | Behaviour |
|---|---|---|---|
| Substring | *(default)* | `dfind report` | any path containing `report` — fast trigram FTS index |
| Glob | `-g` | `dfind -g '*.pdf'` | `*` matches any sequence, `?` matches one character |
| Regexp | `-r` | `dfind -r '2024.*\.pdf$'` | full Go regexp syntax |

Add `-i` to any mode for case-insensitive matching. Note: `-i` with substring falls back to a full-table scan (no FTS index).

### Content search (`-content`)

Searches the full text of indexed files using the Bleve index. Results are ranked by BM25 relevance.

```
dfind -content 'quarterly revenue'
dfind -content -fuzzy 2 'recieve payment'   # fuzzy=2 tolerates more typos
dfind -content -fuzzy 0 'exact phrase'      # exact match only
```

Content search output includes a highlighted excerpt showing the match in context:

```
/home/user/docs/report.pdf
  ...the quarterly revenue figures show a 12% increase over...

/home/user/src/notes.txt
  ...quarterly revenue targets were revised upward...
```

## Archive and package support

When `-archives` is enabled (the default), dscan opens archive and package files and indexes their contents alongside regular files.

**Supported formats:**

| Format | Extensions |
|---|---|
| ZIP | `.zip` |
| TAR (compressed) | `.tar`, `.tar.gz`, `.tgz`, `.tar.bz2`, `.tbz2`, `.tar.xz`, `.txz`, `.tar.zst`, `.tzst` |
| 7-Zip | `.7z` |
| RAR | `.rar` |
| Debian package | `.deb` |
| RPM package | `.rpm` |

**Virtual paths** — members inside archives appear in dfind results as:

```
/path/to/archive.zip::inner/file.txt
/path/to/package.deb::usr/bin/hello
```

**Nested archives** — archives inside archives are expanded recursively up to `-max-depth` (default 3). The virtual path chains each level:

```
/path/to/outer.zip::middle.tar.gz::deep/file.txt
```

Setting `-max-depth 1` expands only the outermost archive. The archive file itself is always indexed regardless of depth.

**Physical path** — all members (at any nesting depth) record the actual on-disk archive as their physical path. If the archive is deleted or moved, all its members are automatically removed from the index on the next scan.

**Content indexing of archive members** — archive members are not content-indexed (only their paths are indexed). Content indexing applies to regular files on disk only.

## Content indexing

When dscan is run with `-content`, it reads the text of each regular file and stores it in the Bleve index for full-text search.

**Supported document types:**

| Type | Extensions |
|---|---|
| Plain text / source code | any file that passes binary detection |
| HTML | `.html`, `.htm` |
| EPUB | `.epub` |
| Microsoft Word | `.docx` |
| OpenDocument Text | `.odt` |
| PDF | `.pdf` |

**Binary detection** — files are checked for null bytes in the first 512 bytes. Files with null bytes are treated as binary and skipped.

**Size limit** — files larger than `-content-limit` (default 10 MB) are skipped to bound memory usage.

**Incremental updates** — re-running dscan with `-content` re-indexes only files whose `mod_time` or `size` has changed. Deleted files are removed from the Bleve index automatically.

## System vs user mode

Currently dfind runs in user mode (no elevated privileges required). System-wide indexing (run by root, shared database) is planned for a future release.
