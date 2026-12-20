package artifact

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
)

const workspaceArtifactNameLimit = 64

type joinedError interface {
	Unwrap() []error
}

// Absent recognizes only a lone native missing-file error, never a joined fault.
func Absent(err error) bool {
	if err == nil || !task.RecordAbsent(err) {
		return false
	}
	var joined joinedError
	if errors.As(err, &joined) {
		return false
	}
	var pathError *os.PathError
	if errors.As(err, &pathError) {
		return true
	}
	var errno syscall.Errno
	return errors.As(err, &errno) && errno == syscall.ENOENT
}

func Validate(operationID, name string, length int64, digest string) error {
	if err := errors.Join(recordid.ValidateTaskID(operationID), taskdigest.ValidateSHA256(digest)); err != nil {
		return err
	}
	if name == "" || len(name) > workspaceArtifactNameLimit || name == "." || name == ".." || filepath.Base(name) != name || strings.ContainsAny(name, "/\\\x00") || length < 0 || length > taskworkspace.MaxWorkspaceArtifactSize {
		return task.ErrEvidenceFault
	}
	return nil
}

// Measurement describes a bounded read. Compare only after the descriptor has
// closed and read, close and context faults have all been accounted for.
type Measurement struct {
	length int64
	digest []byte
}

func Measure(reader io.Reader, length int64) (Measurement, error) {
	digest := sha256.New()
	buffer := make([]byte, 32*1024)
	read, readErr := io.CopyBuffer(digest, io.LimitReader(reader, length+1), buffer)
	if readErr != nil {
		return Measurement{}, readErr
	}
	return Measurement{length: read, digest: digest.Sum(nil)}, nil
}

func (m Measurement) Match(length int64, expectedDigest string) error {
	if m.length != length || hex.EncodeToString(m.digest) != expectedDigest {
		return task.ErrEvidenceFault
	}
	return nil
}
