package gitrepo

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitobject"
	workspacepath "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
)

var (
	// ErrInvalidGitContext reports an inherited Git redirection or malformed
	// operation context that could select a repository other than the one the
	// caller validated.
	ErrInvalidGitContext = errors.New("invalid git context")
	// ErrIdentityMismatch reports a changed or unverifiable source, checkout,
	// registration, or admin backlink identity.
	ErrIdentityMismatch = errors.New("git identity mismatch")
)

// Source is the validated committed source context used by a managed
// checkout. Dirty is an observation only; no dirty source bytes enter a
// checkout or capture. Root and GitDir are immutable provenance needed only
// to provision; afterwards the shared CommonDir is the stable repository
// identity. CommonDirDevice and CommonDirInode pin that directory when
// recorded; sources recorded before this pin omit both.
type Source struct {
	Root            string
	CommonDir       string
	GitDir          string
	RelativeCwd     string
	BaseOID         string
	ObjectFormat    string
	Dirty           bool
	CommonDirDevice uint64 `json:"CommonDirDevice,omitempty"`
	CommonDirInode  uint64 `json:"CommonDirInode,omitempty"`
}

// CommonDirIdentity returns the recorded common-directory identity, if any.
func (s Source) CommonDirIdentity() (workspacepath.DirectoryIdentity, bool) {
	return workspacepath.DirectoryIdentity{Device: s.CommonDirDevice, Inode: s.CommonDirInode}, s.CommonDirInode != 0
}

// WithCommonDirIdentity returns a copy that pins the common directory.
func (s Source) WithCommonDirIdentity(identity workspacepath.DirectoryIdentity) Source {
	s.CommonDirDevice, s.CommonDirInode = identity.Device, identity.Inode
	return s
}

// Checkout identifies one Git-linked managed worktree and its admin
// registration. CheckoutPath is the canonical worktree root; Workdir is the
// source-relative directory where the provider runs. Both are retained
// because Git identity and provider execution have different path owners.
// AdminBacklink is the canonical admin path read from the checkout's .git
// file.
type Checkout struct {
	Source        Source
	CheckoutPath  string
	Workdir       string
	AdminDir      string
	AdminBacklink string
}

func ValidateSourceShape(source Source) error {
	if !hasSourceFields(source) {
		return errors.Join(ErrInvalidGitContext, errors.New("incomplete Git source"))
	}
	if err := gitobject.ValidateObjectFormat(source.ObjectFormat); err != nil {
		return err
	}
	if err := gitobject.ValidateOID(source.BaseOID, source.ObjectFormat); err != nil {
		return fmt.Errorf("invalid source base OID: %w", err)
	}
	return ValidateSourceRelativeCwd(source.RelativeCwd)
}

func hasSourceFields(source Source) bool {
	return source.Root != "" && source.CommonDir != "" && source.GitDir != "" && source.BaseOID != "" && source.ObjectFormat != ""
}

func ValidateSourceRelativeCwd(value string) error {
	if value == "" || strings.ContainsRune(value, '\x00') {
		return errors.Join(ErrInvalidGitContext, errors.New("invalid source relative cwd"))
	}
	relative := filepath.FromSlash(value)
	if filepath.IsAbs(relative) || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.Clean(relative) != relative {
		return errors.Join(ErrInvalidGitContext, errors.New("invalid source relative cwd"))
	}
	return nil
}

func ValidateRevision(revision string) error {
	if revision == "" || strings.ContainsAny(revision, "\x00\r\n") {
		return errors.Join(ErrInvalidGitContext, errors.New("invalid Git revision"))
	}
	return nil
}
