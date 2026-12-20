package artifactfile

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	workspaceartifact "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
)

func Write(scratchDir, name string, run func(io.Writer) error) (capturecontract.CaptureArtifact, error) {
	if name == "" || filepath.Base(name) != name || strings.ContainsRune(name, '\x00') {
		return capturecontract.CaptureArtifact{}, errors.Join(gitrepo.ErrInvalidGitContext, errors.New("invalid Git capture artifact name"))
	}
	path := filepath.Join(scratchDir, name)
	if info, statErr := os.Lstat(path); statErr == nil {
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return capturecontract.CaptureArtifact{}, fmt.Errorf("%w: Git capture artifact path is not a regular file", gitrepo.ErrInvalidGitContext)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return capturecontract.CaptureArtifact{}, fmt.Errorf("inspect Git capture artifact path: %w", statErr)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return capturecontract.CaptureArtifact{}, fmt.Errorf("create Git capture artifact: %w", err)
	}
	writer := &artifactWriter{file: file, limit: workspaceartifact.ArtifactLimit, hash: sha256.New()}
	runErr := run(writer)
	syncErr := file.Sync()
	closeErr := file.Close()
	if runErr != nil || writer.writeErr != nil || syncErr != nil || closeErr != nil {
		removeErr := os.Remove(path)
		return capturecontract.CaptureArtifact{Length: writer.length, SHA256: writer.digest(), OmittedReason: "write"}, errors.Join(runErr, writer.writeErr, syncErr, closeErr, removeErr)
	}
	if writer.overflow {
		if removeErr := os.Remove(path); removeErr != nil {
			return capturecontract.CaptureArtifact{OmittedReason: "limit"}, fmt.Errorf("remove oversized Git capture artifact: %w", removeErr)
		}
		return capturecontract.CaptureArtifact{OmittedReason: "limit"}, nil
	}
	return capturecontract.CaptureArtifact{Path: path, Length: writer.length, SHA256: writer.digest()}, nil
}

type artifactWriter struct {
	file     *os.File
	hash     hashWriter
	length   int64
	limit    int64
	overflow bool
	writeErr error
}

type hashWriter interface {
	Write([]byte) (int, error)
	Sum([]byte) []byte
}

func (w *artifactWriter) Write(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	if w.length > int64(^uint64(0)>>1)-int64(len(data)) {
		w.writeErr = errors.New("git capture artifact length overflow")
		return len(data), nil
	}
	if _, err := w.hash.Write(data); err != nil && w.writeErr == nil {
		w.writeErr = err
	}
	remaining := w.limit - w.length
	if remaining <= 0 {
		w.overflow = true
		w.length += int64(len(data))
		return len(data), nil
	}
	writeData := data
	if int64(len(writeData)) > remaining {
		writeData = writeData[:remaining]
		w.overflow = true
	}
	if len(writeData) > 0 && w.writeErr == nil {
		written, err := w.file.Write(writeData)
		if err != nil && w.writeErr == nil {
			w.writeErr = err
		}
		if written != len(writeData) && w.writeErr == nil {
			w.writeErr = io.ErrShortWrite
		}
	}
	w.length += int64(len(data))
	return len(data), nil
}

func (w *artifactWriter) digest() string {
	return hex.EncodeToString(w.hash.Sum(nil))
}
