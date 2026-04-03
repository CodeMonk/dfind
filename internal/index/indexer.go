package index

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/dave/dfind/internal/db"
)

const batchSize = 1000

// Indexer writes FileRecords to the database, handling upserts and stale pruning.
type Indexer struct {
	db         *db.DB
	tx         *sql.Tx
	txCount    int
	now        func() time.Time // injectable for testing
}

// New creates an Indexer backed by d.
func New(d *db.DB) *Indexer {
	return &Indexer{db: d, now: time.Now}
}

// BeginSession records the current time as the start of a scan session.
// Pass the returned value to PruneStale after scanning is complete.
func (ix *Indexer) BeginSession() time.Time {
	return ix.now()
}

// Upsert inserts or replaces a FileRecord in the database.
// Upserts are automatically batched into transactions of batchSize for performance.
// Call Flush when done to commit any pending batch.
func (ix *Indexer) Upsert(rec FileRecord) error {
	if err := ix.ensureTx(); err != nil {
		return err
	}

	archiveMember := 0
	if rec.IsArchiveMember {
		archiveMember = 1
	}

	var archivePath *string
	if rec.ArchivePath != "" {
		archivePath = &rec.ArchivePath
	}

	indexedAt := ix.now().UnixNano()

	_, err := ix.tx.Exec(`
		INSERT INTO files
			(virtual_path, physical_path, is_archive_member, archive_path,
			 size, mod_time, content_hash, indexed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(virtual_path) DO UPDATE SET
			physical_path     = excluded.physical_path,
			is_archive_member = excluded.is_archive_member,
			archive_path      = excluded.archive_path,
			size              = excluded.size,
			mod_time          = excluded.mod_time,
			content_hash      = excluded.content_hash,
			indexed_at        = excluded.indexed_at
	`,
		rec.VirtualPath,
		rec.PhysicalPath,
		archiveMember,
		archivePath,
		rec.Size,
		rec.ModTime.UnixNano(),
		nilIfEmpty(rec.ContentHash),
		indexedAt,
	)
	if err != nil {
		return fmt.Errorf("upsert %q: %w", rec.VirtualPath, err)
	}

	if err := ix.syncTrigram(rec.VirtualPath); err != nil {
		return fmt.Errorf("sync trigram for %q: %w", rec.VirtualPath, err)
	}

	ix.txCount++
	if ix.txCount >= batchSize {
		return ix.Flush()
	}
	return nil
}

// Flush commits any pending batch transaction. Call after all Upserts are done.
func (ix *Indexer) Flush() error {
	if ix.tx == nil {
		return nil
	}
	if err := ix.tx.Commit(); err != nil {
		ix.tx.Rollback()
		ix.tx = nil
		ix.txCount = 0
		return fmt.Errorf("commit batch: %w", err)
	}
	ix.tx = nil
	ix.txCount = 0
	return nil
}

// ensureTx starts a new transaction if one is not already open.
func (ix *Indexer) ensureTx() error {
	if ix.tx != nil {
		return nil
	}
	tx, err := ix.db.DB.Begin()
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	ix.tx = tx
	return nil
}

// syncTrigram updates the files_trgm FTS index for the given virtual_path.
// Must be called within an active transaction (ensureTx already called).
func (ix *Indexer) syncTrigram(virtualPath string) error {
	var rowid int64
	err := ix.tx.QueryRow(`SELECT id FROM files WHERE virtual_path = ?`, virtualPath).Scan(&rowid)
	if err != nil {
		return fmt.Errorf("get rowid: %w", err)
	}

	if _, err := ix.tx.Exec(`DELETE FROM files_trgm WHERE rowid = ?`, rowid); err != nil {
		return fmt.Errorf("delete from files_trgm: %w", err)
	}
	if _, err := ix.tx.Exec(
		`INSERT INTO files_trgm(rowid, virtual_path) VALUES (?, ?)`,
		rowid, virtualPath,
	); err != nil {
		return fmt.Errorf("insert into files_trgm: %w", err)
	}
	return nil
}

// PruneStale deletes records under root that were not touched during the
// session that started at sessionStart. This removes files that were deleted
// from disk since the last scan.
func (ix *Indexer) PruneStale(root string, sessionStart time.Time) error {
	// Flush any pending batch before pruning so all indexed_at values are committed.
	if err := ix.Flush(); err != nil {
		return err
	}

	cutoff := sessionStart.UnixNano()

	rows, err := ix.db.DB.Query(
		`SELECT id FROM files WHERE physical_path LIKE ? AND indexed_at < ?`,
		root+"%", cutoff,
	)
	if err != nil {
		return fmt.Errorf("query stale rows: %w", err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	for _, id := range ids {
		if _, err := ix.db.DB.Exec(`DELETE FROM files_trgm WHERE rowid = ?`, id); err != nil {
			return fmt.Errorf("delete trgm for id %d: %w", id, err)
		}
		if _, err := ix.db.DB.Exec(`DELETE FROM files WHERE id = ?`, id); err != nil {
			return fmt.Errorf("delete files for id %d: %w", id, err)
		}
	}
	return nil
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
