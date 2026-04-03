// Package content wraps a Bleve full-text index for dfind content search.
// Each document is identified by its virtual_path (the same string used in the
// SQLite filename index). Two fields are stored:
//   - "body"       — original-case text, for case-sensitive search
//   - "body_lower" — lowercased text,    for case-insensitive search
//
// Both fields use a unicode tokenizer with no lowercasing filter. The
// body_lower field achieves case-insensitive search by pre-lowercasing the
// content at index time, so a lowercased query matches correctly.
package content

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/mapping"

	// Register the "custom" analyzer type and "unicode" tokenizer used by newMapping.
	_ "github.com/blevesearch/bleve/v2/analysis/analyzer/custom"
	_ "github.com/blevesearch/bleve/v2/analysis/tokenizer/unicode"
)

// ContentResult is a single content-search hit.
type ContentResult struct {
	VirtualPath string
	Snippets    []string // highlighted excerpts (may be empty)
	Score       float64  // BM25 rank
}

// Index wraps a Bleve index.
type Index struct {
	b bleve.Index
}

// doc is the Bleve document shape. Both fields use the case_sensitive analyzer;
// body_lower stores pre-lowercased text so that case-insensitive queries work.
type doc struct {
	Body      string `json:"body"`
	BodyLower string `json:"body_lower"`
}

// newMapping returns a Bleve index mapping with explicit per-field analyzers.
// Both fields use a unicode tokenizer with no lowercase filter. Case-insensitive
// search is achieved by querying body_lower with a pre-lowercased query term.
func newMapping() (*mapping.IndexMappingImpl, error) {
	m := bleve.NewIndexMapping()
	if err := m.AddCustomAnalyzer("case_sensitive", map[string]interface{}{
		"type":          "custom",
		"tokenizer":     "unicode",
		"token_filters": []interface{}{},
	}); err != nil {
		return nil, fmt.Errorf("register case_sensitive analyzer: %w", err)
	}

	// Assign the case_sensitive analyzer to both fields explicitly so that
	// neither field ever lowercases tokens during analysis.
	bodyField := bleve.NewTextFieldMapping()
	bodyField.Analyzer = "case_sensitive"
	bodyField.Store = true

	bodyLowerField := bleve.NewTextFieldMapping()
	bodyLowerField.Analyzer = "case_sensitive"
	bodyLowerField.Store = false // no need to retrieve; used for matching only

	docMapping := bleve.NewDocumentMapping()
	docMapping.AddFieldMappingsAt("body", bodyField)
	docMapping.AddFieldMappingsAt("body_lower", bodyLowerField)

	m.DefaultMapping = docMapping
	m.DefaultAnalyzer = "case_sensitive"
	return m, nil
}

// Open opens an existing on-disk Bleve index.
func Open(path string) (*Index, error) {
	b, err := bleve.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open bleve index %q: %w", path, err)
	}
	return &Index{b: b}, nil
}

// New creates or opens a Bleve index at path.
func New(path string) (*Index, error) {
	if _, err := os.Stat(path); err == nil {
		return Open(path)
	}
	m, err := newMapping()
	if err != nil {
		return nil, err
	}
	b, err := bleve.New(path, m)
	if err != nil {
		return nil, fmt.Errorf("create bleve index %q: %w", path, err)
	}
	return &Index{b: b}, nil
}

// NewMemory creates an in-memory Bleve index (for tests).
func NewMemory() (*Index, error) {
	m, err := newMapping()
	if err != nil {
		return nil, err
	}
	b, err := bleve.NewMemOnly(m)
	if err != nil {
		return nil, fmt.Errorf("create in-memory bleve index: %w", err)
	}
	return &Index{b: b}, nil
}

// Close closes the underlying Bleve index.
func (idx *Index) Close() error {
	return idx.b.Close()
}

// IndexDoc indexes or re-indexes a document.
// id is the virtual_path; text is the extracted plain text.
func (idx *Index) IndexDoc(id, text string) error {
	d := doc{
		Body:      text,
		BodyLower: strings.ToLower(text),
	}
	if err := idx.b.Index(id, d); err != nil {
		return fmt.Errorf("bleve index %q: %w", id, err)
	}
	return nil
}

// DeleteDoc removes a document from the index by its virtual_path.
func (idx *Index) DeleteDoc(id string) error {
	if err := idx.b.Delete(id); err != nil {
		return fmt.Errorf("bleve delete %q: %w", id, err)
	}
	return nil
}

// Search queries the index for term, returning up to maxResults BM25-ranked results.
// When caseInsensitive is true, the query is lowercased and matched against the
// pre-lowercased body_lower field. Otherwise the original-case body field is used.
// fuzziness sets the Levenshtein edit distance (0 = exact, 1 = one typo, etc.).
func (idx *Index) Search(term string, caseInsensitive bool, fuzziness, maxResults int) ([]ContentResult, error) {
	var queryTerm, fieldName string
	if caseInsensitive {
		queryTerm = strings.ToLower(term)
		fieldName = "body_lower"
	} else {
		queryTerm = term
		fieldName = "body"
	}

	mq := bleve.NewMatchQuery(queryTerm)
	mq.FieldVal = fieldName
	mq.Fuzziness = fuzziness

	req := bleve.NewSearchRequest(mq)
	req.Size = maxResults
	req.Highlight = bleve.NewHighlightWithStyle("html")

	res, err := idx.b.Search(req)
	if err != nil {
		return nil, fmt.Errorf("bleve search %q: %w", term, err)
	}

	out := make([]ContentResult, 0, len(res.Hits))
	for _, hit := range res.Hits {
		cr := ContentResult{
			VirtualPath: hit.ID,
			Score:       hit.Score,
		}
		for _, frags := range hit.Fragments {
			cr.Snippets = append(cr.Snippets, frags...)
		}
		out = append(out, cr)
	}
	return out, nil
}

// BlevePathFor returns the Bleve index path that corresponds to a given SQLite
// database path. The index lives in the same directory with the same base name
// but a .bleve extension instead of .db (or any other extension).
func BlevePathFor(dbPath string) string {
	ext := filepath.Ext(dbPath)
	if ext == "" {
		return dbPath + ".bleve"
	}
	return dbPath[:len(dbPath)-len(ext)] + ".bleve"
}

// DefaultBlevePath returns the Bleve index path alongside the default SQLite database.
func DefaultBlevePath() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate user config dir: %w", err)
	}
	return BlevePathFor(filepath.Join(configDir, "dfind", "dfind.db")), nil
}
