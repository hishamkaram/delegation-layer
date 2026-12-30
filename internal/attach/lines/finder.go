// Package lines finds whole lines in a file that may still be growing.
package lines

import (
	"bytes"
	"errors"
	"io"
)

const blockBytes = 64 << 10

// Line is a byte range without its newline. Next is where the line after it
// starts; it equals End while the newline is missing.
type Line struct{ Start, End, Next int64 }

// Finder reads each byte once: it remembers how far it looked for the end of a
// long line, and keeps what it read past the end of a short one.
type Finder struct {
	file         io.ReaderAt
	start, found int64
	block        []byte
	// unread is the part of block from found on.
	unread []byte
}

func NewFinder(file io.ReaderAt, start int64) *Finder {
	return &Finder{file: file, start: start, found: start}
}

// Next returns the next finished line within the first size bytes. The size
// must not shrink between calls, and written bytes must not change.
func (f *Finder) Next(size int64) (Line, bool, error) {
	for {
		if len(f.unread) == 0 {
			if f.found >= size {
				return Line{}, false, nil
			}
			if f.block == nil {
				f.block = make([]byte, blockBytes)
			}
			var err error
			if f.unread, err = readBlock(f.file, f.block[:min(blockBytes, size-f.found)], f.found); err != nil {
				return Line{}, false, err
			}
		}
		if index := bytes.IndexByte(f.unread, '\n'); index >= 0 {
			end := f.found + int64(index)
			line := Line{Start: f.start, End: end, Next: end + 1}
			f.start, f.found, f.unread = line.Next, line.Next, f.unread[index+1:]
			return line, true, nil
		}
		f.found += int64(len(f.unread))
		f.unread = nil
	}
}

// Rest returns the unfinished line at the end of the first size bytes. Use it
// only once nothing more can be written and Next found no other line.
func (f *Finder) Rest(size int64) (Line, bool) {
	if f.start >= size {
		return Line{}, false
	}
	line := Line{Start: f.start, End: size, Next: size}
	f.start, f.found = size, size
	return line, true
}

// TailStart returns the start of the line that holds the first of the last
// tail bytes, so a reader that starts there sees only whole lines.
func TailStart(file io.ReaderAt, size, tail int64) (int64, error) {
	end := size - tail
	block := make([]byte, blockBytes)
	for end > 0 {
		start := max(end-blockBytes, 0)
		data, err := readBlock(file, block[:end-start], start)
		if err != nil {
			return 0, err
		}
		if index := bytes.LastIndexByte(data, '\n'); index >= 0 {
			return start + int64(index) + 1, nil
		}
		end = start
	}
	return 0, nil
}

func readBlock(file io.ReaderAt, block []byte, offset int64) ([]byte, error) {
	n, err := file.ReadAt(block, offset)
	if n == len(block) {
		return block, nil
	}
	if err == nil || errors.Is(err, io.EOF) {
		return nil, io.ErrUnexpectedEOF
	}
	return nil, err
}
