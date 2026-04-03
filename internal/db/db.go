package db

import (
	"database/sql"
	"database/sql/driver"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"modernc.org/sqlite"
)

func init() {
	// Register the REGEXP function globally so that all connections support
	// WHERE col REGEXP ? without any per-connection setup.
	sqlite.MustRegisterFunction("regexp", &sqlite.FunctionImpl{
		NArgs:         2,
		Deterministic: true,
		Scalar: func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			pattern, ok := args[0].(string)
			if !ok {
				return nil, fmt.Errorf("regexp: pattern must be a string")
			}
			s, ok := args[1].(string)
			if !ok {
				return int64(0), nil // non-string input never matches
			}
			re, err := regexp.Compile(pattern)
			if err != nil {
				return nil, fmt.Errorf("regexp: invalid pattern %q: %w", pattern, err)
			}
			if re.MatchString(s) {
				return int64(1), nil
			}
			return int64(0), nil
		},
	})
}

// DB wraps a *sql.DB with dfind-specific helpers.
type DB struct {
	DB *sql.DB
}

// Open opens (or creates) the dfind SQLite database at path.
// Pass ":memory:" for an in-memory database (useful in tests).
func Open(path string) (*DB, error) {
	sqlDB, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %q: %w", path, err)
	}

	// Single connection ensures WAL mode consistency and avoids
	// database/sql pool spinning up connections before PRAGMAs apply.
	sqlDB.SetMaxOpenConns(1)

	d := &DB{DB: sqlDB}

	if err := d.init(); err != nil {
		sqlDB.Close()
		return nil, err
	}

	return d, nil
}

// Close closes the underlying database connection.
func (d *DB) Close() error {
	return d.DB.Close()
}

// DefaultDBPath returns the platform-appropriate default database path.
func DefaultDBPath() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate user config dir: %w", err)
	}
	return filepath.Join(configDir, "dfind", "dfind.db"), nil
}

func (d *DB) init() error {
	if err := d.setPragmas(); err != nil {
		return err
	}
	return d.migrate()
}

func (d *DB) setPragmas() error {
	pragmas := []string{
		`PRAGMA journal_mode = WAL`,
		`PRAGMA foreign_keys = ON`,
		`PRAGMA synchronous = NORMAL`,
	}
	for _, p := range pragmas {
		if _, err := d.DB.Exec(p); err != nil {
			return fmt.Errorf("exec %q: %w", p, err)
		}
	}
	return nil
}

func (d *DB) migrate() error {
	_, err := d.DB.Exec(schema001)
	if err != nil {
		return fmt.Errorf("apply schema: %w", err)
	}
	return nil
}

const schema001 = `
CREATE TABLE IF NOT EXISTS files (
    id                INTEGER PRIMARY KEY,
    virtual_path      TEXT    NOT NULL UNIQUE,
    physical_path     TEXT    NOT NULL,
    is_archive_member INTEGER NOT NULL DEFAULT 0,
    archive_path      TEXT,
    size              INTEGER NOT NULL DEFAULT 0,
    mod_time          INTEGER NOT NULL DEFAULT 0,
    content_hash      TEXT,
    indexed_at        INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_files_physical ON files(physical_path);
CREATE INDEX IF NOT EXISTS idx_files_mod_time  ON files(mod_time);

CREATE VIRTUAL TABLE IF NOT EXISTS files_trgm USING fts5(
    virtual_path,
    tokenize = 'trigram case_sensitive 1'
);
`
