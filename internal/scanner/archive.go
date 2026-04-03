package scanner

import (
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cavaliergopher/cpio"
	"github.com/cavaliergopher/rpm"
	"github.com/mholt/archives"

	"github.com/dave/dfind/internal/index"
)

const (
	defaultMaxDepth = 3
	defaultMaxBytes = 256 << 20 // 256 MB — max nested archive buffered in RAM
)

// archiveExtensions is the set of extensions CanExpand recognises.
// Bare compression (.gz, .bz2, .xz) is intentionally excluded — those
// are single-file wrappers, not multi-file archives.
var archiveExtensions = []string{
	".zip",
	".tar",
	".tar.gz", ".tgz",
	".tar.bz2", ".tbz2",
	".tar.xz", ".txz",
	".tar.zst", ".tzst",
	".tar.br",
	".tar.lz4",
	".tar.sz",
	".7z",
	".rar",
	".deb",
	".rpm",
}

// Expander extracts file records from archive files, recursively expanding
// nested archives up to MaxDepth levels deep.
type Expander struct {
	// MaxDepth is the maximum nesting depth. Default (0) → defaultMaxDepth.
	MaxDepth int

	// MaxBytes is the max bytes to buffer a nested archive in RAM.
	// Default (0) → defaultMaxBytes.
	MaxBytes int64
}

func (e *Expander) maxDepth() int {
	if e.MaxDepth <= 0 {
		return defaultMaxDepth
	}
	return e.MaxDepth
}

func (e *Expander) maxBytes() int64 {
	if e.MaxBytes <= 0 {
		return defaultMaxBytes
	}
	return e.MaxBytes
}

// CanExpand reports whether path is a supported multi-file archive format.
func (e *Expander) CanExpand(path string) bool {
	lower := strings.ToLower(path)
	for _, ext := range archiveExtensions {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

// ExpandFile opens the physical archive at physPath and calls fn for every
// member (recursively for nested archives up to MaxDepth).
func (e *Expander) ExpandFile(
	physPath string,
	archiveMtime time.Time,
	fn func(index.FileRecord) error,
) error {
	f, err := os.Open(physPath)
	if err != nil {
		return fmt.Errorf("open %q: %w", physPath, err)
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat %q: %w", physPath, err)
	}

	return e.expandReader(f, fi.Size(), filepath.Base(physPath), physPath, physPath, archiveMtime, 1, fn)
}

// expandReader dispatches to the right format handler and recurses.
// depth starts at 1 for the top-level physical file.
func (e *Expander) expandReader(
	r io.Reader,
	size int64,
	filename string,      // base name, for format detection
	virtualPrefix string, // path prefix for member virtual paths
	physPath string,      // always the root on-disk archive
	archiveMtime time.Time,
	depth int,
	fn func(index.FileRecord) error,
) error {
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, ".deb"):
		return e.expandDeb(r, virtualPrefix, physPath, archiveMtime, depth, fn)
	case strings.HasSuffix(lower, ".rpm"):
		return e.expandRpm(r, virtualPrefix, physPath, archiveMtime, depth, fn)
	default:
		return e.expandViaLib(r, size, filename, virtualPrefix, physPath, archiveMtime, depth, fn)
	}
}

// expandViaLib uses github.com/mholt/archives to extract members.
func (e *Expander) expandViaLib(
	r io.Reader,
	size int64,
	filename string,
	virtualPrefix string,
	physPath string,
	archiveMtime time.Time,
	depth int,
	fn func(index.FileRecord) error,
) error {
	ctx := context.Background()
	format, stream, err := archives.Identify(ctx, filename, r)
	if err != nil {
		return fmt.Errorf("identify %q: %w", filename, err)
	}

	extractor, ok := format.(archives.Extractor)
	if !ok {
		return fmt.Errorf("%q: format does not support extraction", filename)
	}

	return extractor.Extract(ctx, stream, func(ctx context.Context, info archives.FileInfo) error {
		if info.IsDir() {
			return nil
		}

		memberName := info.NameInArchive
		virtualPath := virtualPrefix + "::" + memberName

		rec := index.FileRecord{
			VirtualPath:     virtualPath,
			PhysicalPath:    physPath,
			IsArchiveMember: true,
			ArchivePath:     physPath,
			Size:            info.FileInfo.Size(),
			ModTime:         archiveMtime,
		}
		if err := fn(rec); err != nil {
			return err
		}

		// Recurse into nested archives.
		if depth < e.maxDepth() && e.CanExpand(memberName) {
			rc, err := info.Open()
			if err != nil {
				return nil // can't open — skip nested expansion
			}
			defer rc.Close()
			buf, err := io.ReadAll(io.LimitReader(rc, e.maxBytes()))
			if err != nil {
				return nil
			}
			_ = e.expandReader(
				bytes.NewReader(buf), int64(len(buf)),
				filepath.Base(memberName), virtualPath,
				physPath, archiveMtime, depth+1, fn,
			)
		}
		return nil
	})
}

// expandDeb reads an ar-format .deb and recurses into the data.tar.* member.
func (e *Expander) expandDeb(
	r io.Reader,
	virtualPrefix string,
	physPath string,
	archiveMtime time.Time,
	depth int,
	fn func(index.FileRecord) error,
) error {
	// ar magic: "!<arch>\n"
	magic := make([]byte, 8)
	if _, err := io.ReadFull(r, magic); err != nil || string(magic) != "!<arch>\n" {
		return fmt.Errorf("not a valid ar/deb archive")
	}

	for {
		hdr := make([]byte, 60)
		_, err := io.ReadFull(r, hdr)
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return err
		}
		if hdr[58] != '`' || hdr[59] != '\n' {
			return fmt.Errorf("invalid ar member header")
		}

		name := strings.TrimRight(string(hdr[0:16]), " ")
		var memberSize int64
		fmt.Sscanf(strings.TrimRight(string(hdr[48:58]), " "), "%d", &memberSize)

		lr := io.LimitReader(r, memberSize)

		if strings.HasPrefix(strings.ToLower(name), "data.tar") {
			// The data member contains the actual file tree.
			buf, err := io.ReadAll(lr)
			if err != nil {
				return err
			}
			if depth <= e.maxDepth() {
				_ = e.expandReader(
					bytes.NewReader(buf), int64(len(buf)),
					name, virtualPrefix,
					physPath, archiveMtime, depth+1, fn,
				)
			}
		} else {
			io.Copy(io.Discard, lr)
		}

		if memberSize%2 != 0 {
			io.ReadFull(r, make([]byte, 1)) // ar even-byte padding
		}
	}
	return nil
}

// expandRpm parses an RPM file and extracts files from its CPIO payload.
func (e *Expander) expandRpm(
	r io.Reader,
	virtualPrefix string,
	physPath string,
	archiveMtime time.Time,
	_ int,
	fn func(index.FileRecord) error,
) error {
	pkg, err := rpm.Read(r)
	if err != nil {
		return fmt.Errorf("read rpm header: %w", err)
	}
	// After rpm.Read, r is positioned at the (compressed) CPIO payload.

	var payloadReader io.Reader
	switch strings.ToLower(pkg.PayloadCompression()) {
	case "gzip":
		gr, err := gzip.NewReader(r)
		if err != nil {
			return fmt.Errorf("rpm gzip: %w", err)
		}
		defer gr.Close()
		payloadReader = gr
	case "bzip2":
		payloadReader = bzip2.NewReader(r)
	case "xz":
		rc, err := archives.Xz{}.OpenReader(r)
		if err != nil {
			return fmt.Errorf("rpm xz: %w", err)
		}
		defer rc.Close()
		payloadReader = rc
	case "zstd":
		rc, err := archives.Zstd{}.OpenReader(r)
		if err != nil {
			return fmt.Errorf("rpm zstd: %w", err)
		}
		defer rc.Close()
		payloadReader = rc
	default:
		payloadReader = r // try reading raw
	}

	cr := cpio.NewReader(payloadReader)
	for {
		hdr, err := cr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("cpio: %w", err)
		}
		if hdr.Mode.IsDir() || hdr.Name == "TRAILER!!!" {
			continue
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		rec := index.FileRecord{
			VirtualPath:     virtualPrefix + "::" + name,
			PhysicalPath:    physPath,
			IsArchiveMember: true,
			ArchivePath:     physPath,
			Size:            hdr.Size,
			ModTime:         archiveMtime,
		}
		if err := fn(rec); err != nil {
			return err
		}
	}
	return nil
}
