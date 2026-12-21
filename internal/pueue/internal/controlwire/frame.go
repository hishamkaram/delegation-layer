package controlwire

import (
	"encoding/binary"
	"io"
	"net"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
)

const (
	WriteTimeout     = 2 * time.Second
	MaxRequestBytes  = 256 << 10
	MaxResponseBytes = 8 << 20
)

type Event struct {
	SchemaVersion int     `json:"schema_version"`
	Stage         string  `json:"stage"`
	Result        *Result `json:"result,omitempty"`
}

func WriteEvent(connection net.Conn, event Event) error {
	if connection == nil {
		return net.ErrClosed
	}
	if err := connection.SetWriteDeadline(time.Now().Add(WriteTimeout)); err != nil {
		return err
	}
	return WriteFrame(connection, event, MaxResponseBytes)
}

func WriteFrame[T any](writer io.Writer, value T, limit int) error {
	data, err := controlrecord.MarshalCanonical(value)
	if err != nil {
		return err
	}
	if len(data) == 0 || len(data) > limit {
		return controlrecord.ErrControlRecordTooBig
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(data)))
	if err = writeControlBytes(writer, header[:]); err != nil {
		return err
	}
	return writeControlBytes(writer, data)
}

func writeControlBytes(writer io.Writer, data []byte) error {
	for len(data) > 0 {
		written, err := writer.Write(data)
		if written > 0 {
			data = data[written:]
		}
		if err != nil {
			return err
		}
		if written == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

func ReadFrame[T any](reader io.Reader, limit int) (T, error) {
	var zero T
	var header [4]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return zero, err
	}
	size := int(binary.BigEndian.Uint32(header[:]))
	if size <= 0 || size > limit {
		return zero, controlrecord.ErrControlRecordTooBig
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(reader, data); err != nil {
		return zero, err
	}
	if err := controlrecord.ValidateJSONStructure(data); err != nil {
		return zero, err
	}
	if err := controlrecord.DecodeStrict(data, &zero); err != nil {
		return zero, err
	}
	return zero, nil
}
