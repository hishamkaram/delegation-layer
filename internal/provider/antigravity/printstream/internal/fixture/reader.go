package fixture

import (
	"io"
)

type Reader struct {
	Data   []byte
	Chunk  int
	Offset int
	EOF    bool
}

func (r *Reader) Read(p []byte) (int, error) {
	if r.Offset == len(r.Data) {
		r.EOF = true
		return 0, io.EOF
	}
	size := r.Chunk
	if size <= 0 || size > len(p) {
		size = len(p)
	}
	if remaining := len(r.Data) - r.Offset; size > remaining {
		size = remaining
	}
	copy(p[:size], r.Data[r.Offset:r.Offset+size])
	r.Offset += size
	return size, nil
}
