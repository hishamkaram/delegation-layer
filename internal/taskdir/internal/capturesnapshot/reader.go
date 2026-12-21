package capturesnapshot

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"hash"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

// New consumes a bounded view of the caller's stream. At EOF it opens
// an independent descriptor to verify snapshot identity and content and
// closes that descriptor before reporting success.
func New(info os.FileInfo, f io.ReaderAt, reopen func() (*os.File, error)) io.Reader {
	return &reader{
		reopen: reopen, initial: info,
		reader: io.NewSectionReader(f, 0, info.Size()+1), digest: sha256.New(),
	}
}

type reader struct {
	reopen  func() (*os.File, error)
	initial os.FileInfo
	reader  io.Reader
	digest  hash.Hash
	count   int64
	checked bool
}

func (r *reader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if n > 0 {
		if _, hashErr := r.digest.Write(p[:n]); hashErr != nil {
			return n, hashErr
		}
		r.count += int64(n)
	}
	if errors.Is(err, io.EOF) && !r.checked {
		r.checked = true
		if checkErr := r.validateSnapshot(); checkErr != nil {
			return n, checkErr
		}
	}
	return n, err
}

func (r *reader) validateSnapshot() (resultErr error) {
	if r.count != r.initial.Size() {
		return task.ErrEvidenceFault
	}
	current, err := r.reopen()
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, current.Close()) }()
	info, err := current.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(r.initial, info) || info.Size() != r.initial.Size() || !info.ModTime().Equal(r.initial.ModTime()) {
		return task.ErrEvidenceFault
	}
	digest := sha256.New()
	n, err := io.Copy(digest, io.NewSectionReader(current, 0, info.Size()+1))
	if err != nil {
		return err
	}
	if n != r.count || !bytes.Equal(digest.Sum(nil), r.digest.Sum(nil)) {
		return task.ErrEvidenceFault
	}
	return nil
}
