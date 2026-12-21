//go:build linux || darwin

package leasewire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
)

func ReadFrame(reader io.Reader) ([]byte, error) {
	var header [8]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint64(header[:])
	if size > 4096 {
		return nil, errors.New("oversized shutdown fixture frame")
	}
	data := make([]byte, int(size))
	_, err := io.ReadFull(reader, data)
	return data, err
}

func WriteFrame(writer io.Writer, data []byte) error {
	var header [8]byte
	binary.BigEndian.PutUint64(header[:], uint64(len(data)))
	_, err := io.Copy(writer, io.MultiReader(bytes.NewReader(header[:]), bytes.NewReader(data)))
	return err
}
