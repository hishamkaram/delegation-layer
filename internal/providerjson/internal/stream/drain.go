// Package stream drains native evidence independently of the parser verdict.
package stream

import "io"

const (
	BufferSize    = 32 * 1024
	maxEmptyReads = 100
)

// Drain borrows the reader and hands each chunk to feed until the reader
// ends. Only the exact io.EOF sentinel means success. A joined error can
// include a separate storage failure. Framing and finalization stay with
// the caller, including whether to flush an incomplete final record.
func Drain(reader io.Reader, feed func([]byte), invalidCount func(int) error) (int64, error) {
	var buffer [BufferSize]byte
	var size int64
	noProgress := 0
	for {
		n, err := reader.Read(buffer[:])
		if n < 0 || n > len(buffer) {
			return size, invalidCount(n)
		}
		if n > 0 {
			size += int64(n)
			noProgress = 0
			if feed != nil {
				feed(buffer[:n])
			}
		} else if err == nil {
			noProgress++
			if noProgress >= maxEmptyReads {
				return size, io.ErrNoProgress
			}
		}
		if err == io.EOF {
			return size, nil
		}
		if err != nil {
			return size, err
		}
	}
}
