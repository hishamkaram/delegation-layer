// Package stdoutline locates one record of a task's raw stdout.
package stdoutline

// Location is a record's one-based line and the zero-based byte offset of its
// first byte. The zero value names no record.
type Location struct {
	Line   uint64
	Offset int64
}
