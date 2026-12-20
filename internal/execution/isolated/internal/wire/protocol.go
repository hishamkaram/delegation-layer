package wire

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

const OwnerMode = "--native-command-owner"

type Request struct {
	Unlimited        bool     `json:"unlimited,omitempty"`
	NullOutput       bool     `json:"null_output,omitempty"`
	ID               string   `json:"id"`
	ExecutableBase64 string   `json:"executable_base64"`
	ArgumentsBase64  []string `json:"arguments_base64"`
	DirectoryBase64  string   `json:"directory_base64"`
	Deadline         string   `json:"deadline"`
}

type Identity struct {
	NullOutput                bool
	Unlimited                 bool
	ID, Executable, Directory string
	Arguments                 []string
	Deadline                  time.Time
}

func NewRequest(id, executable, directory string, args []string, deadline time.Time, finite bool) Request {
	arguments := make([]string, len(args))
	for index, argument := range args {
		arguments[index] = base64.StdEncoding.EncodeToString([]byte(argument))
	}
	request := Request{ID: id, ExecutableBase64: base64.StdEncoding.EncodeToString([]byte(executable)), ArgumentsBase64: arguments, DirectoryBase64: base64.StdEncoding.EncodeToString([]byte(directory)), Deadline: deadline.UTC().Format(time.RFC3339Nano)}
	if !finite {
		request.Unlimited, request.Deadline = true, ""
	}
	return request
}

func Validate(request Request) error {
	_, err := Decode(request)
	return err
}

func Decode(request Request) (Identity, error) {
	var identity Identity
	if err := recordid.ValidateTaskID(request.ID); err != nil {
		return identity, err
	}
	deadline, err := Deadline(request)
	if err != nil {
		return identity, err
	}
	if len(request.ArgumentsBase64) == 0 || len(request.ArgumentsBase64) > 1024 {
		return identity, errors.New("invalid native command argument count")
	}
	executable, err := base64.StdEncoding.Strict().DecodeString(request.ExecutableBase64)
	if err != nil {
		return identity, fmt.Errorf("decode native executable: %w", err)
	}
	directory, err := base64.StdEncoding.Strict().DecodeString(request.DirectoryBase64)
	if err != nil {
		return identity, fmt.Errorf("decode native directory: %w", err)
	}
	identity = Identity{Unlimited: request.Unlimited, NullOutput: request.NullOutput, ID: request.ID, Executable: string(executable), Directory: string(directory), Deadline: deadline, Arguments: make([]string, len(request.ArgumentsBase64))}
	for index, encoded := range request.ArgumentsBase64 {
		argument, decodeErr := base64.StdEncoding.Strict().DecodeString(encoded)
		if decodeErr != nil {
			return Identity{}, fmt.Errorf("decode native argument %d: %w", index, decodeErr)
		}
		identity.Arguments[index] = string(argument)
	}
	return identity, validateNativeIdentity(identity)
}

func validateNativeIdentity(identity Identity) error {
	if !filepath.IsAbs(identity.Executable) || !filepath.IsAbs(identity.Directory) {
		return errors.New("invalid native command path")
	}
	if strings.ContainsRune(identity.Executable, 0) || strings.ContainsRune(identity.Directory, 0) {
		return errors.New("invalid native command path")
	}
	for _, argument := range identity.Arguments {
		if strings.ContainsRune(argument, 0) {
			return errors.New("invalid native command argument")
		}
	}
	return nil
}

// The framing follows the existing one-shot control owner. Only immutable
// command identity crosses it; environment and output use inherited streams.
func Write[T any](writer io.Writer, value T) error {
	data, err := controlrecord.MarshalCanonical(value)
	if err != nil {
		return err
	}
	if len(data) == 0 || len(data) > controlrecord.MaxControlRecordSize {
		return controlrecord.ErrControlRecordTooBig
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(data)))
	if err := WriteBytes(writer, header[:]); err != nil {
		return err
	}
	return WriteBytes(writer, data)
}

// WriteBytes sends one frame fragment, including any remainder after a partial write.
func WriteBytes(writer io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := writer.Write(data)
		if n < 0 || n > len(data) {
			return io.ErrShortWrite
		}
		data = data[n:]
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

func Read[T any](reader io.Reader) (T, error) {
	var value T
	var header [4]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return value, err
	}
	size := binary.BigEndian.Uint32(header[:])
	if size == 0 || size > controlrecord.MaxControlRecordSize {
		return value, controlrecord.ErrControlRecordTooBig
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(reader, data); err != nil {
		return value, err
	}
	if err := controlrecord.DecodeStrict(data, &value); err != nil {
		return value, err
	}
	return value, nil
}

func Deadline(request Request) (time.Time, error) {
	if request.Unlimited && request.Deadline == "" {
		return time.Time{}, nil
	}
	deadline, err := time.Parse(time.RFC3339Nano, request.Deadline)
	if err != nil || deadline.IsZero() || request.Unlimited {
		return time.Time{}, errors.New("invalid native command deadline")
	}
	return deadline, nil
}
