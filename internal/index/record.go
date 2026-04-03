package index

import "time"

// FileRecord is the unit of data the scanner produces and the indexer stores.
type FileRecord struct {
	// VirtualPath is the queryable path shown to users.
	// For regular files it equals PhysicalPath.
	// For archive members: "/path/to/archive.zip::nested/file.txt"
	VirtualPath string

	// PhysicalPath is the actual path on disk.
	PhysicalPath string

	// IsArchiveMember is true when this record came from inside an archive.
	IsArchiveMember bool

	// ArchivePath is the physical path to the containing archive.
	// Empty for regular files.
	ArchivePath string

	// Size is the file size in bytes (uncompressed for archive members).
	Size int64

	// ModTime is the modification time of the physical file
	// (the archive's mtime for archive members).
	ModTime time.Time

	// ContentHash is a fast hash of the file content, used for change detection.
	// Populated during Phase 3 content indexing.
	ContentHash string
}

// VirtualPath constructs a virtual path for an archive member.
// The "::" separator is illegal in both POSIX and Windows paths.
func ArchiveMemberPath(archivePath, memberPath string) string {
	return archivePath + "::" + memberPath
}
