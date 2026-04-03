// Package extractor extracts plain text from files for content indexing.
// Supported formats: plain text/source code, HTML, EPUB, DOCX, ODT, PDF.
// Binary files (null-byte check) and files exceeding the size limit return
// an empty string without error.
package extractor

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ledongthuc/pdf"
	"golang.org/x/net/html"
)

// Extract reads the file at path and returns its plain-text content.
// Files larger than maxBytes or detected as binary return ("", nil).
// Unsupported formats fall back to binary-detected plain-text extraction.
func Extract(path string, maxBytes int64) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("stat %q: %w", path, err)
	}
	if info.Size() > maxBytes {
		return "", nil
	}

	lower := strings.ToLower(path)
	switch {
	case strings.HasSuffix(lower, ".pdf"):
		return extractPDF(path)
	case strings.HasSuffix(lower, ".docx"):
		return extractDocx(path)
	case strings.HasSuffix(lower, ".odt"):
		return extractOdt(path)
	case strings.HasSuffix(lower, ".epub"):
		return extractEpub(path)
	case strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm"):
		return extractHTML(path)
	default:
		return extractText(path)
	}
}

// extractText reads the file as UTF-8 and returns it if it is not binary.
func extractText(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %q: %w", path, err)
	}
	if isBinary(data) {
		return "", nil
	}
	return string(data), nil
}

// extractHTML strips HTML tags from a file and returns the text nodes.
func extractHTML(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open %q: %w", path, err)
	}
	defer f.Close()
	return stripHTML(f), nil
}

// stripHTML walks an HTML parse tree and collects text nodes.
func stripHTML(r io.Reader) string {
	doc, err := html.Parse(r)
	if err != nil {
		return ""
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			t := strings.TrimSpace(n.Data)
			if t != "" {
				if b.Len() > 0 {
					b.WriteByte(' ')
				}
				b.WriteString(t)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return b.String()
}

// extractDocx reads a .docx (Office Open XML) zip and collects <w:t> text.
func extractDocx(path string) (string, error) {
	r, err := zip.OpenReader(path)
	if err != nil {
		return "", fmt.Errorf("open docx %q: %w", path, err)
	}
	defer r.Close()

	for _, f := range r.File {
		if f.Name != "word/document.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", fmt.Errorf("open word/document.xml: %w", err)
		}
		defer rc.Close()
		return extractXMLText(rc, "t"), nil
	}
	return "", nil
}

// extractOdt reads an .odt (OpenDocument) zip and collects text from content.xml.
func extractOdt(path string) (string, error) {
	r, err := zip.OpenReader(path)
	if err != nil {
		return "", fmt.Errorf("open odt %q: %w", path, err)
	}
	defer r.Close()

	for _, f := range r.File {
		if f.Name != "content.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", fmt.Errorf("open content.xml: %w", err)
		}
		defer rc.Close()
		return extractXMLText(rc, "p"), nil
	}
	return "", nil
}

// extractXMLText decodes XML from r and returns the concatenated character
// data of all elements whose local name equals localName.
func extractXMLText(r io.Reader, localName string) string {
	dec := xml.NewDecoder(r)
	var b strings.Builder
	var inTarget bool
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == localName {
				inTarget = true
			}
		case xml.EndElement:
			if t.Name.Local == localName {
				inTarget = false
			}
		case xml.CharData:
			if inTarget {
				text := strings.TrimSpace(string(t))
				if text != "" {
					if b.Len() > 0 {
						b.WriteByte(' ')
					}
					b.WriteString(text)
				}
			}
		}
	}
	return b.String()
}

// extractEpub reads an .epub (zip) and strips HTML from all .html/.xhtml members.
func extractEpub(path string) (string, error) {
	r, err := zip.OpenReader(path)
	if err != nil {
		return "", fmt.Errorf("open epub %q: %w", path, err)
	}
	defer r.Close()

	var b strings.Builder
	for _, f := range r.File {
		lower := strings.ToLower(f.Name)
		if !strings.HasSuffix(lower, ".html") && !strings.HasSuffix(lower, ".xhtml") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		text := stripHTML(rc)
		rc.Close()
		if text != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(text)
		}
	}
	return b.String(), nil
}

// extractPDF uses github.com/ledongthuc/pdf to extract plain text.
func extractPDF(path string) (string, error) {
	f, r, err := pdf.Open(path)
	if err != nil {
		return "", fmt.Errorf("open pdf %q: %w", path, err)
	}
	defer f.Close()

	var b bytes.Buffer
	textReader, err := r.GetPlainText()
	if err != nil {
		return "", fmt.Errorf("pdf GetPlainText %q: %w", path, err)
	}
	if _, err := io.Copy(&b, textReader); err != nil {
		return "", fmt.Errorf("pdf read text %q: %w", path, err)
	}
	return b.String(), nil
}

// isBinary reports whether data looks like a binary file by checking for
// null bytes in the first 512 bytes.
func isBinary(data []byte) bool {
	check := data
	if len(check) > 512 {
		check = check[:512]
	}
	return bytes.IndexByte(check, 0) != -1
}
