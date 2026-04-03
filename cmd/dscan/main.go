// dscan — scans a directory tree and indexes file paths into a dfind database.
//
// Usage:
//
//	dscan -root /path/to/scan [-db /path/to/dfind.db] [-bleve /path/to/dfind.bleve] [-exclude .git,node_modules] [-v]
package main

import (
	"errors"
	"flag"
	"fmt"
	iofs "io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dave/dfind/internal/content"
	idb "github.com/dave/dfind/internal/db"
	"github.com/dave/dfind/internal/extractor"
	"github.com/dave/dfind/internal/index"
	"github.com/dave/dfind/internal/scanner"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		log.Fatalf("dscan: %v", err)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("dscan", flag.ContinueOnError)

	var (
		dbPath         string
		root           string
		exclude        string
		verbose        bool
		expandArchives bool
		maxDepth       int
		doContent      bool
		contentLimit   int64
	)

	fs.StringVar(&dbPath, "db", "", "path to database file (default: OS config dir)")
	fs.StringVar(&root, "root", "", "directory to scan (required)")
	fs.StringVar(&exclude, "exclude", ".git,node_modules", "comma-separated directory names to skip")
	fs.BoolVar(&verbose, "v", false, "verbose: print each file as it is indexed")
	fs.BoolVar(&expandArchives, "archives", true, "index contents of archive and package files")
	fs.IntVar(&maxDepth, "max-depth", 3, "maximum nesting depth for archive-in-archive expansion")
	fs.BoolVar(&doContent, "content", false, "extract and index file text content in Bleve")
	fs.Int64Var(&contentLimit, "content-limit", 10<<20, "max file size in bytes to content-index")

	if err := fs.Parse(args); err != nil {
		return err // includes flag.ErrHelp when -h is passed
	}

	if root == "" {
		fs.Usage()
		return fmt.Errorf("-root is required")
	}

	if dbPath == "" {
		var err error
		dbPath, err = idb.DefaultDBPath()
		if err != nil {
			return fmt.Errorf("resolve default DB path: %w", err)
		}
	}

	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return fmt.Errorf("create DB directory: %w", err)
	}

	d, err := idb.Open(dbPath)
	if err != nil {
		return fmt.Errorf("open database %q: %w", dbPath, err)
	}
	defer d.Close()

	// Open Bleve index only if content indexing is requested.
	// The Bleve index always lives alongside the SQLite database (same name, .bleve extension).
	var contentIdx *content.Index
	if doContent {
		blevePath := content.BlevePathFor(dbPath)
		contentIdx, err = content.New(blevePath)
		if err != nil {
			return fmt.Errorf("open Bleve index %q: %w", blevePath, err)
		}
		defer contentIdx.Close()
	}

	var excludeDirs []string
	for _, e := range strings.Split(exclude, ",") {
		if e = strings.TrimSpace(e); e != "" {
			excludeDirs = append(excludeDirs, e)
		}
	}

	expander := &scanner.Expander{MaxDepth: maxDepth}
	cfg := &scanner.Config{Exclude: excludeDirs}
	walker := scanner.NewFSWalker(os.DirFS(root), cfg)
	ix := index.New(d)
	sessionStart := ix.BeginSession()

	var (
		scanned int
		members int
		skipped int
		cindexed int // content-indexed file count
	)

	err = walker.Walk(".", func(path string, entry iofs.DirEntry, walkErr error) error {
		if walkErr != nil {
			log.Printf("warning: %s: %v", path, walkErr)
			return nil
		}
		if entry.IsDir() {
			return nil
		}

		info, err := entry.Info()
		if err != nil {
			log.Printf("warning: stat %s: %v", path, err)
			skipped++
			return nil
		}

		physPath := filepath.Join(root, path)

		rec := index.FileRecord{
			VirtualPath:  physPath,
			PhysicalPath: physPath,
			Size:         info.Size(),
			ModTime:      info.ModTime(),
		}
		if err := ix.Upsert(rec); err != nil {
			log.Printf("warning: index %s: %v", physPath, err)
			skipped++
			return nil
		}
		scanned++
		if verbose {
			log.Printf("indexed %s", physPath)
		}

		// Content indexing (regular files only, not archive members).
		if contentIdx != nil {
			text, err := extractor.Extract(physPath, contentLimit)
			if err != nil {
				log.Printf("warning: extract %s: %v", physPath, err)
			} else if text != "" {
				if err := contentIdx.IndexDoc(physPath, text); err != nil {
					log.Printf("warning: content index %s: %v", physPath, err)
				} else {
					cindexed++
					if verbose {
						log.Printf("  content indexed %s", physPath)
					}
				}
			}
		}

		// Expand archive contents.
		if expandArchives && expander.CanExpand(physPath) {
			if err := expander.ExpandFile(physPath, info.ModTime(), func(m index.FileRecord) error {
				members++
				if verbose {
					log.Printf("  member %s", m.VirtualPath)
				}
				return ix.Upsert(m)
			}); err != nil {
				log.Printf("warning: expand %s: %v", physPath, err)
			}
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("walk %q: %w", root, err)
	}

	if err := ix.Flush(); err != nil {
		return fmt.Errorf("flush index: %w", err)
	}

	if err := ix.PruneStale(root, sessionStart); err != nil {
		return fmt.Errorf("prune stale: %w", err)
	}

	if doContent {
		log.Printf("dscan: indexed %d files, %d archive members, %d content-indexed, skipped %d (session started %s)",
			scanned, members, cindexed, skipped, sessionStart.Format(time.RFC3339))
	} else {
		log.Printf("dscan: indexed %d files, %d archive members, skipped %d (session started %s)",
			scanned, members, skipped, sessionStart.Format(time.RFC3339))
	}
	return nil
}
