// dfind — searches dfind indices for files matching a pattern or content query.
//
// Usage:
//
//	dfind [flags] PATTERN
//	dfind -r PATTERN        regexp search
//	dfind -g PATTERN        glob search
//	dfind -i PATTERN        case-insensitive substring search
//	dfind PATTERN           case-sensitive substring search (default)
//	dfind -content QUERY    full-text content search via Bleve
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	htmlpkg "html"
	"log"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/dave/dfind/internal/content"
	idb "github.com/dave/dfind/internal/db"
	"github.com/dave/dfind/internal/query"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		log.Fatalf("dfind: %v", err)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("dfind", flag.ContinueOnError)

	var (
		dbPath          string
		useRegexp       bool
		useGlob         bool
		caseInsensitive bool
		maxResults      int
		longFmt         bool
		verbose         bool
		doContent       bool
		fuzzy           int
	)

	fs.StringVar(&dbPath, "db", "", "path to database file (default: OS config dir); Bleve index is co-located")
	fs.BoolVar(&useRegexp, "r", false, "treat PATTERN as a regular expression")
	fs.BoolVar(&useGlob, "g", false, "treat PATTERN as a glob (e.g. *.go)")
	fs.BoolVar(&caseInsensitive, "i", false, "case-insensitive matching (works with all modes)")
	fs.IntVar(&maxResults, "n", 100, "maximum number of results")
	fs.BoolVar(&longFmt, "l", false, "long format: show size and modification time")
	fs.BoolVar(&verbose, "v", false, "verbose: print search metadata before results")
	fs.BoolVar(&doContent, "content", false, "search file content (Bleve) instead of file paths")
	fs.IntVar(&fuzzy, "fuzzy", 1, "edit distance for -content fuzzy matching (0 = exact)")

	if err := fs.Parse(args); err != nil {
		return err // includes flag.ErrHelp when -h is passed
	}

	if fs.NArg() == 0 {
		fs.Usage()
		return fmt.Errorf("PATTERN is required")
	}
	pattern := fs.Arg(0)

	if useRegexp && useGlob {
		return fmt.Errorf("cannot use -r and -g together")
	}
	if doContent && (useRegexp || useGlob) {
		return fmt.Errorf("cannot use -content with -r or -g")
	}

	// Resolve dbPath once; both content and path search use it.
	if dbPath == "" {
		var err error
		dbPath, err = idb.DefaultDBPath()
		if err != nil {
			return fmt.Errorf("resolve default DB path: %w", err)
		}
	}

	if doContent {
		return runContentSearch(dbPath, pattern, caseInsensitive, fuzzy, maxResults, verbose)
	}
	return runPathSearch(dbPath, pattern, useRegexp, useGlob, caseInsensitive, maxResults, longFmt, verbose)
}

func runContentSearch(dbPath, pattern string, caseInsensitive bool, fuzzy, maxResults int, verbose bool) error {
	blevePath := content.BlevePathFor(dbPath)

	if _, err := os.Stat(blevePath); os.IsNotExist(err) {
		return fmt.Errorf("Bleve index not found at %q — run dscan -content first", blevePath)
	}

	idx, err := content.Open(blevePath)
	if err != nil {
		return fmt.Errorf("open Bleve index %q: %w", blevePath, err)
	}
	defer idx.Close()

	if verbose {
		fmt.Fprintf(os.Stderr, "search: mode=content fuzzy=%d pattern=%q bleve=%s\n",
			fuzzy, pattern, blevePath)
	}

	results, err := idx.Search(pattern, caseInsensitive, fuzzy, maxResults)
	if err != nil {
		return fmt.Errorf("content search: %w", err)
	}

	if verbose {
		fmt.Fprintf(os.Stderr, "%d result(s)\n", len(results))
	}

	if len(results) == 0 {
		fmt.Fprintln(os.Stderr, "no results")
		return nil
	}

	for _, r := range results {
		path := filepath.ToSlash(r.VirtualPath)

		// Archive members (contain ::) can't be opened directly; show path + snippets.
		if strings.Contains(r.VirtualPath, "::") {
			fmt.Fprintln(os.Stdout, path)
			printSnippets(r.Snippets)
			continue
		}

		// Regular file: scan for matching lines with line numbers.
		// isText distinguishes "readable text file with no match" from "binary/unreadable".
		lineMatches, isText := findMatchingLines(r.VirtualPath, pattern, caseInsensitive)
		if len(lineMatches) > 0 {
			for _, m := range lineMatches {
				fmt.Fprintf(os.Stdout, "%s:%d: %s\n", path, m.line, m.text)
			}
		} else if !isText {
			// Binary or non-text format (PDF etc.): trust Bleve's match, show snippets.
			fmt.Fprintln(os.Stdout, path)
			printSnippets(r.Snippets)
		}
		// Text file with no line matches: Bleve's result was a fuzzy/case mismatch — skip.
	}
	return nil
}

type lineMatch struct {
	line int
	text string
}

// findMatchingLines opens path and scans for lines containing any word from query.
// Returns (matches, true) for readable text files (even when no lines match).
// Returns (nil, false) for binary files, unreadable files, or on I/O error —
// indicating the caller should fall back to Bleve snippets.
func findMatchingLines(path, query string, caseInsensitive bool) ([]lineMatch, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()

	// Binary check on first 512 bytes.
	probe := make([]byte, 512)
	n, _ := f.Read(probe)
	for _, b := range probe[:n] {
		if b == 0 {
			return nil, false // binary
		}
	}
	if _, err := f.Seek(0, 0); err != nil {
		return nil, false
	}

	terms := strings.Fields(query)
	if caseInsensitive {
		for i, t := range terms {
			terms[i] = strings.ToLower(t)
		}
	}

	var matches []lineMatch
	sc := bufio.NewScanner(f)
	lineNum := 0
	for sc.Scan() {
		lineNum++
		line := sc.Text()
		cmpLine := line
		if caseInsensitive {
			cmpLine = strings.ToLower(line)
		}
		for _, term := range terms {
			if strings.Contains(cmpLine, term) {
				matches = append(matches, lineMatch{lineNum, strings.TrimSpace(line)})
				break
			}
		}
	}
	return matches, true // text file — caller trusts this result even if empty
}

func printSnippets(snippets []string) {
	for _, s := range snippets {
		clean := stripHighlightTags(s)
		fmt.Fprintf(os.Stdout, "  ...%s...\n", strings.TrimSpace(clean))
	}
}

// stripHighlightTags removes Bleve's <mark> tags and unescapes HTML entities.
func stripHighlightTags(s string) string {
	s = strings.ReplaceAll(s, "<mark>", "")
	s = strings.ReplaceAll(s, "</mark>", "")
	return htmlpkg.UnescapeString(s)
}

func runPathSearch(dbPath, pattern string, useRegexp, useGlob, caseInsensitive bool, maxResults int, longFmt, verbose bool) error {
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		return fmt.Errorf("database not found at %q — run dscan first", dbPath)
	}

	d, err := idb.Open(dbPath)
	if err != nil {
		return fmt.Errorf("open database %q: %w", dbPath, err)
	}
	defer d.Close()

	mode := query.ModeSubstring
	modeName := "substring"
	if useRegexp {
		mode = query.ModeRegexp
		modeName = "regexp"
	} else if useGlob {
		mode = query.ModeGlob
		modeName = "glob"
	}

	if verbose {
		caseStr := "sensitive"
		if caseInsensitive {
			caseStr = "insensitive"
		}
		fmt.Fprintf(os.Stderr, "search: mode=%s case=%s pattern=%q db=%s\n",
			modeName, caseStr, pattern, dbPath)
	}

	q := query.Query{
		Pattern:         pattern,
		Mode:            mode,
		MaxResults:      maxResults,
		CaseInsensitive: caseInsensitive,
	}

	results, err := query.Search(d, q)
	if err != nil {
		return fmt.Errorf("search: %w", err)
	}

	if verbose {
		fmt.Fprintf(os.Stderr, "%d result(s)\n", len(results))
	}

	if len(results) == 0 {
		fmt.Fprintln(os.Stderr, "no results")
		return nil
	}

	if longFmt {
		tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "PATH\tSIZE\tMODIFIED")
		for _, r := range results {
			fmt.Fprintf(tw, "%s\t%d\t%s\n",
				r.VirtualPath,
				r.Size,
				r.ModTime.Format(time.DateTime),
			)
		}
		tw.Flush()
	} else {
		for _, r := range results {
			fmt.Fprintln(os.Stdout, filepath.ToSlash(r.VirtualPath))
		}
	}

	return nil
}
