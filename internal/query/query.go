package query

import (
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/dave/dfind/internal/db"
)

// SearchMode controls how the Pattern is interpreted.
type SearchMode int

const (
	ModeSubstring SearchMode = iota // trigram FTS MATCH — fast substring on any position
	ModeGlob                        // SQLite GLOB — case-sensitive, * and ? wildcards
	ModeRegexp                      // registered REGEXP UDF
	ModeFuzzyContent                // Phase 3: FTS5 MATCH on content_fts
)

// Query describes a search request.
type Query struct {
	Pattern         string
	Mode            SearchMode
	MaxResults      int
	CaseInsensitive bool // if true, match regardless of letter case
}

// Result is a single search result.
type Result struct {
	VirtualPath  string
	PhysicalPath string
	Size         int64
	ModTime      time.Time
	// Phase 3 fields:
	Snippet string
	Rank    float64
}

// Search executes q against d and returns matching Results.
func Search(d *db.DB, q Query) ([]Result, error) {
	if q.MaxResults <= 0 {
		q.MaxResults = 100
	}

	switch q.Mode {
	case ModeSubstring:
		return searchSubstring(d, q)
	case ModeGlob:
		return searchGlob(d, q)
	case ModeRegexp:
		return searchRegexp(d, q)
	default:
		return nil, fmt.Errorf("unsupported search mode %d", q.Mode)
	}
}

func searchSubstring(d *db.DB, q Query) ([]Result, error) {
	var (
		rows *sql.Rows
		err  error
	)

	if q.CaseInsensitive {
		// Bypass the trigram FTS index; use LOWER() on both sides.
		// Trade-off: full table scan, but correct for case-insensitive matching.
		rows, err = d.DB.Query(`
			SELECT virtual_path, physical_path, size, mod_time
			FROM files
			WHERE LOWER(virtual_path) LIKE '%' || LOWER(?) || '%'
			ORDER BY virtual_path
			LIMIT ?
		`, q.Pattern, q.MaxResults)
	} else {
		// The FTS5 trigram tokenizer supports substring search, but the FTS5 query
		// language treats characters like . ( ) * as special. Wrap the user pattern
		// in double quotes to make it a literal phrase search. Escape any embedded
		// double quotes by doubling them (standard FTS5 quoting).
		escaped := strings.ReplaceAll(q.Pattern, `"`, `""`)
		ftsQuery := `"` + escaped + `"`
		rows, err = d.DB.Query(`
			SELECT f.virtual_path, f.physical_path, f.size, f.mod_time
			FROM files f
			WHERE f.id IN (
				SELECT rowid FROM files_trgm WHERE files_trgm MATCH ?
			)
			ORDER BY f.virtual_path
			LIMIT ?
		`, ftsQuery, q.MaxResults)
	}
	if err != nil {
		return nil, fmt.Errorf("substring search: %w", err)
	}
	defer rows.Close()
	return scanResults(rows)
}

func searchGlob(d *db.DB, q Query) ([]Result, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if q.CaseInsensitive {
		// Lowercase both stored path and pattern so GLOB matches case-insensitively.
		rows, err = d.DB.Query(`
			SELECT virtual_path, physical_path, size, mod_time
			FROM files
			WHERE LOWER(virtual_path) GLOB LOWER(?)
			ORDER BY virtual_path
			LIMIT ?
		`, q.Pattern, q.MaxResults)
	} else {
		rows, err = d.DB.Query(`
			SELECT virtual_path, physical_path, size, mod_time
			FROM files
			WHERE virtual_path GLOB ?
			ORDER BY virtual_path
			LIMIT ?
		`, q.Pattern, q.MaxResults)
	}
	if err != nil {
		return nil, fmt.Errorf("glob search: %w", err)
	}
	defer rows.Close()
	return scanResults(rows)
}

func searchRegexp(d *db.DB, q Query) ([]Result, error) {
	pattern := q.Pattern
	if q.CaseInsensitive && !strings.HasPrefix(pattern, "(?i)") {
		pattern = "(?i)" + pattern
	}

	// Validate the regexp before sending it to SQLite so we return a
	// clear Go error rather than a SQLite error string.
	if _, err := regexp.Compile(pattern); err != nil {
		return nil, fmt.Errorf("invalid regexp %q: %w", pattern, err)
	}

	rows, err := d.DB.Query(`
		SELECT virtual_path, physical_path, size, mod_time
		FROM files
		WHERE virtual_path REGEXP ?
		ORDER BY virtual_path
		LIMIT ?
	`, pattern, q.MaxResults)
	if err != nil {
		return nil, fmt.Errorf("regexp search: %w", err)
	}
	defer rows.Close()
	return scanResults(rows)
}

func scanResults(rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}) ([]Result, error) {
	var results []Result
	for rows.Next() {
		var r Result
		var modTimeNano int64
		if err := rows.Scan(&r.VirtualPath, &r.PhysicalPath, &r.Size, &modTimeNano); err != nil {
			return nil, fmt.Errorf("scan row: %w", err)
		}
		r.ModTime = time.Unix(0, modTimeNano)
		results = append(results, r)
	}
	return results, rows.Err()
}
