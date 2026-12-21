package indexinventory

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitoutput"
)

func Identity(inventoryDigest string, visible []byte) string {
	identity := sha256.Sum256([]byte(inventoryDigest + "\n" + hex.EncodeToString(visible) + "\n"))
	return hex.EncodeToString(identity[:])
}

// indexInventorySink receives the two private views derived from one real
// index inventory.
type indexInventorySink struct {
	overlay      io.Writer
	skip         io.Writer
	workdir      string
	objectFormat string
}

func Copy(input io.Reader, overlay, skip io.Writer, workdir, objectFormat string) (string, error) {
	sink := indexInventorySink{overlay: overlay, skip: skip, workdir: workdir, objectFormat: objectFormat}
	reader := bufio.NewReader(input)
	digest := sha256.New()
	for {
		record, readErr := gitoutput.ReadNUL(reader)
		if errors.Is(readErr, io.EOF) {
			return hex.EncodeToString(digest.Sum(nil)), nil
		}
		if readErr != nil {
			return "", readErr
		}
		terminated := append(append([]byte(nil), record...), 0)
		if _, err := digest.Write(terminated); err != nil {
			return "", fmt.Errorf("digest current Git index: %w", err)
		}
		if err := sink.route(record); err != nil {
			return "", err
		}
	}
}

// route validates one "<tag> <mode> <object> <stage>\t<path>" record and
// forwards its stage-zero entry and absent skip-worktree path.
func (s indexInventorySink) route(record []byte) error {
	tag, entry, stageZero, err := decode(record, s.objectFormat)
	if err != nil {
		return err
	}
	if stageZero {
		if _, err = s.overlay.Write(append(append([]byte(nil), entry...), 0)); err != nil {
			return fmt.Errorf("write private Git index overlay: %w", err)
		}
	}
	if tag != 'S' && tag != 's' {
		return nil
	}
	return s.recordAbsentSkipped(entry[indexRecordSeparator(entry)+1:])
}

func (s indexInventorySink) recordAbsentSkipped(gitPath []byte) error {
	path, err := worktreeRelativePath(s.workdir, gitPath)
	if err != nil {
		return err
	}
	if _, statErr := os.Lstat(path); statErr == nil {
		return nil
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("inspect skipped Git path: %w", statErr)
	}
	if _, err = s.skip.Write(append(append([]byte(nil), gitPath...), 0)); err != nil {
		return fmt.Errorf("write skipped Git path: %w", err)
	}
	return nil
}

func worktreeRelativePath(workdir string, gitPath []byte) (string, error) {
	if len(gitPath) == 0 || strings.ContainsRune(string(gitPath), '\x00') {
		return "", errors.Join(gitrepo.ErrIdentityMismatch, errors.New("invalid Git worktree path"))
	}
	relative := filepath.FromSlash(string(gitPath))
	if filepath.IsAbs(relative) {
		return "", errors.Join(gitrepo.ErrIdentityMismatch, errors.New("absolute Git worktree path"))
	}
	joined := filepath.Join(workdir, relative)
	rel, err := filepath.Rel(workdir, joined)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errors.Join(gitrepo.ErrIdentityMismatch, errors.New("git worktree path escapes checkout"))
	}
	return joined, nil
}
