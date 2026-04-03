package extractor

import (
	"archive/zip"
	"archive/tar"
	"compress/gzip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---- fixture helpers --------------------------------------------------------

func writePlainText(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func writeHTML(t *testing.T, dir string) string {
	t.Helper()
	content := `<!DOCTYPE html><html><head><title>Test</title></head>
<body><h1>Hello World</h1><p>This is a <b>test</b> document.</p></body></html>`
	return writePlainText(t, dir, "test.html", content)
}

func writeDocx(t *testing.T, dir string) string {
	t.Helper()
	// Minimal DOCX: zip with word/document.xml containing <w:t> elements
	p := filepath.Join(dir, "test.docx")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	// word/document.xml with some text
	docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:wpc="http://schemas.microsoft.com/office/word/2010/wordprocessingCanvas"
    xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p><w:r><w:t>Hello from</w:t></w:r><w:r><w:t xml:space="preserve"> DOCX</w:t></w:r></w:p>
    <w:p><w:r><w:t>Second paragraph</w:t></w:r></w:p>
  </w:body>
</w:document>`
	fw, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	fw.Write([]byte(docXML))
	zw.Close()
	return p
}

func writeOdt(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "test.odt")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	// content.xml with text:p elements
	contentXML := `<?xml version="1.0" encoding="UTF-8"?>
<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"
    xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0">
  <office:body>
    <office:text>
      <text:p>Hello from ODT</text:p>
      <text:p>Another paragraph here</text:p>
    </office:text>
  </office:body>
</office:document-content>`
	fw, err := zw.Create("content.xml")
	if err != nil {
		t.Fatal(err)
	}
	fw.Write([]byte(contentXML))
	zw.Close()
	return p
}

func writeEpub(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "test.epub")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)

	// mimetype
	fw, _ := zw.Create("mimetype")
	fw.Write([]byte("application/epub+zip"))

	// chapter HTML
	fw, _ = zw.Create("OEBPS/chapter1.html")
	fw.Write([]byte(`<html><body><p>Hello from EPUB chapter one</p></body></html>`))

	fw, _ = zw.Create("OEBPS/chapter2.xhtml")
	fw.Write([]byte(`<html><body><p>Second chapter content here</p></body></html>`))

	zw.Close()
	return p
}

func writeBinary(t *testing.T, dir string) string {
	t.Helper()
	data := []byte{0x00, 0x01, 0x02, 0x03, 0xFF, 0xFE}
	return writePlainText(t, dir, "binary.bin", string(data))
}

func writeTarGzFile(t *testing.T, dir string) string {
	t.Helper()
	// A .tar.gz is binary — should be skipped by binary detection
	p := filepath.Join(dir, "archive.tar.gz")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	content := "inside"
	tw.WriteHeader(&tar.Header{Name: "file.txt", Size: int64(len(content)), Mode: 0o644})
	tw.Write([]byte(content))
	tw.Close()
	gw.Close()
	return p
}

// ---- tests ------------------------------------------------------------------

func TestExtract_PlainText(t *testing.T) {
	dir := t.TempDir()
	p := writePlainText(t, dir, "notes.txt", "Hello plain text world")
	text, err := Extract(p, 10<<20)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if !strings.Contains(text, "Hello plain text world") {
		t.Errorf("expected text to contain 'Hello plain text world', got: %q", text)
	}
}

func TestExtract_HTML(t *testing.T) {
	dir := t.TempDir()
	p := writeHTML(t, dir)
	text, err := Extract(p, 10<<20)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if !strings.Contains(text, "Hello World") {
		t.Errorf("expected 'Hello World' in extracted text, got: %q", text)
	}
	if strings.Contains(text, "<h1>") {
		t.Errorf("HTML tags should be stripped, but found in: %q", text)
	}
}

func TestExtract_Docx(t *testing.T) {
	dir := t.TempDir()
	p := writeDocx(t, dir)
	text, err := Extract(p, 10<<20)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if !strings.Contains(text, "Hello from") {
		t.Errorf("expected 'Hello from' in extracted text, got: %q", text)
	}
	if !strings.Contains(text, "DOCX") {
		t.Errorf("expected 'DOCX' in extracted text, got: %q", text)
	}
}

func TestExtract_Odt(t *testing.T) {
	dir := t.TempDir()
	p := writeOdt(t, dir)
	text, err := Extract(p, 10<<20)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if !strings.Contains(text, "Hello from ODT") {
		t.Errorf("expected 'Hello from ODT' in extracted text, got: %q", text)
	}
}

func TestExtract_Epub(t *testing.T) {
	dir := t.TempDir()
	p := writeEpub(t, dir)
	text, err := Extract(p, 10<<20)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if !strings.Contains(text, "EPUB chapter one") {
		t.Errorf("expected 'EPUB chapter one' in extracted text, got: %q", text)
	}
	if !strings.Contains(text, "Second chapter") {
		t.Errorf("expected 'Second chapter' in extracted text, got: %q", text)
	}
}

func TestExtract_Binary_ReturnsEmpty(t *testing.T) {
	dir := t.TempDir()
	p := writeBinary(t, dir)
	text, err := Extract(p, 10<<20)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if text != "" {
		t.Errorf("expected empty text for binary file, got: %q", text)
	}
}

func TestExtract_SizeLimit(t *testing.T) {
	dir := t.TempDir()
	// Write 100 bytes of plain text
	p := writePlainText(t, dir, "big.txt", strings.Repeat("x", 100))
	// Limit to 50 bytes — should return empty (skipped)
	text, err := Extract(p, 50)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if text != "" {
		t.Errorf("expected empty text when file exceeds size limit, got: %q", text)
	}
}

func TestExtract_SourceCode(t *testing.T) {
	dir := t.TempDir()
	p := writePlainText(t, dir, "main.go", `package main

import "fmt"

func main() {
	fmt.Println("hello world")
}`)
	text, err := Extract(p, 10<<20)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if !strings.Contains(text, "hello world") {
		t.Errorf("expected source text, got: %q", text)
	}
}

func TestExtract_TarGz_Binary(t *testing.T) {
	dir := t.TempDir()
	p := writeTarGzFile(t, dir)
	text, err := Extract(p, 10<<20)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if text != "" {
		t.Errorf("expected empty text for .tar.gz (binary), got: %q", text)
	}
}

func TestExtract_NonExistent(t *testing.T) {
	_, err := Extract("/no/such/file.txt", 10<<20)
	if err == nil {
		t.Error("expected error for non-existent file, got nil")
	}
}

// TestIsBinary checks the null-byte detection directly.
func TestIsBinary(t *testing.T) {
	cases := []struct {
		data []byte
		want bool
	}{
		{[]byte("hello world"), false},
		{[]byte{0x00, 0x01}, true},
		{[]byte("text with \x00 null"), true},
		{[]byte{}, false},
	}
	for _, tc := range cases {
		got := isBinary(tc.data)
		if got != tc.want {
			t.Errorf("isBinary(%q) = %v, want %v", tc.data, got, tc.want)
		}
	}
}

// ---- HTML stripping (internal) ----------------------------------------------

func TestStripHTML(t *testing.T) {
	html := `<html><body><h1>Title</h1><p>Para <b>bold</b> text.</p></body></html>`
	got := stripHTML(bytes.NewReader([]byte(html)))
	if !strings.Contains(got, "Title") {
		t.Errorf("expected 'Title' in stripped text, got: %q", got)
	}
	if !strings.Contains(got, "bold") {
		t.Errorf("expected 'bold' in stripped text, got: %q", got)
	}
	if strings.Contains(got, "<") {
		t.Errorf("HTML tags remain in stripped text: %q", got)
	}
}
