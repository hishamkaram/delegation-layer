// Package rootrefusal decides why an existing state root cannot be used. The
// store openers apply it once, so every command reports the same cause.
package rootrefusal

import (
	"errors"
	"io/fs"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/privatefile"

	"golang.org/x/sys/unix"
)

// Reason codes of a refused state root. Programs read them as the control
// fact's reason_code.
const (
	NotInitialized    = "state_root_not_initialized"
	Unsafe            = "state_root_unsafe"
	Invalid           = "state_root_invalid"
	SchemaUnsupported = "state_root_schema_unsupported"
	AccessDenied      = "state_root_access_denied"
)

const (
	factKind   = "state_root"
	nextAction = "check_root"
	recordName = "root.json"
	lockName   = ".maintenance.lock"
	rootName   = "directory"
)

// Directory classifies a failure to resolve or open the root directory.
func Directory(err error) error {
	if refused, known := common(err); known {
		return refused
	}
	switch {
	case every(err, fs.ErrPermission):
		return refuse(AccessDenied, rootName, "The operating system denied access to the state root. Check --root, the owner and mode of its directory, which must be 0700, and the permissions of each folder above it.", err)
	case task.RecordAbsent(err):
		return refuse(NotInitialized, recordName, "The state root directory does not exist. Check --root; a dispatch creates a new state root.", err)
	case every(err, unix.ENOTDIR):
		return refuse(Invalid, rootName, "The state root, or a folder above it, is not a directory. Check --root.", err)
	case every(err, unix.ELOOP):
		return refuse(Invalid, rootName, "The state root is a symbolic link. Pass the directory it points to as --root.", err)
	}
	return err
}

// Record classifies a failure to open or read root.json.
func Record(err error) error {
	if refused, known := common(err); known {
		return refused
	}
	switch {
	case every(err, fs.ErrPermission):
		return fileDenied(recordName, err)
	case task.RecordAbsent(err):
		return refuse(NotInitialized, recordName, "The state root is not initialized: it has no root.json. Check --root; a dispatch initializes a new state root.", err)
	case every(err, unix.ELOOP):
		return refuse(Invalid, recordName, "The state root's root.json is a symbolic link, not a file. Check --root, or restore root.json from a backup.", err)
	}
	return err
}

// Content classifies a root.json that was read but does not hold a valid record.
func Content(err error) error {
	if undecided(err) {
		return err
	}
	if errors.Is(err, recordfault.ErrUnsupportedSchema) {
		return refuse(SchemaUnsupported, recordName, "The state root's root.json uses a schema that this Delegate does not support. Use the Delegate version that wrote it, or a newer one.", err)
	}
	return refuse(Invalid, recordName, "The state root's root.json is damaged. Check --root, or restore root.json from a backup.", err)
}

// Lock classifies a failure to open the maintenance lock of an existing root.
func Lock(err error) error {
	if refused, known := common(err); known {
		return refused
	}
	if every(err, fs.ErrPermission) {
		return fileDenied(lockName, err)
	}
	if task.RecordAbsent(err) {
		return refuse(Invalid, lockName, "The state root is incomplete: its .maintenance.lock is missing. Check --root, or restore the state root from a backup.", err)
	}
	if every(err, unix.EISDIR) || every(err, unix.ELOOP) {
		return notRegular(lockName, err)
	}
	return err
}

// IsReason reports whether a public reason code is one of this package's.
func IsReason(code string) bool {
	switch code {
	case NotInitialized, Unsafe, Invalid, SchemaUnsupported, AccessDenied:
		return true
	}
	return false
}

// Of returns the refusal when it explains the whole error. A close or storage
// fault joined beside it keeps the caller's own classification.
func Of(err error) *controlfact.ControlFactError {
	var fact *controlfact.ControlFactError
	if !errors.As(err, &fact) || fact.FactKind != factKind || !prooferr.Explains(fact, err) {
		return nil
	}
	return fact
}

func common(err error) (error, bool) {
	if undecided(err) {
		return err, true
	}
	if metadata, unsafe := privatefile.UnsafeOnly(err); unsafe {
		if metadata.WrongType && !metadata.Directory {
			return notRegular(metadata.Name(), err), true
		}
		if metadata.Directory {
			return refuse(Unsafe, rootName, "Delegate refuses the state root: its directory must belong to you with mode 0700. Check its owner, then run chmod 700 on it.", err), true
		}
		return refuse(Unsafe, metadata.Name(), "Delegate refuses the state root: its "+metadata.Name()+" must be a file that belongs to you with mode 0600. Check its owner, then run chmod 600 on it.", err), true
	}
	return nil, false
}

// undecided leaves interruptions, failed proofs and existing refusals alone.
func undecided(err error) bool {
	return err == nil || Of(err) != nil || prooferr.ContextInterruptionOnly(err) || errors.Is(err, prooferr.ErrUncertainDurability)
}

func every(err, target error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, target) })
}

func notRegular(name string, cause error) error {
	return refuse(Invalid, name, "The state root's "+name+" is not a regular file. Check --root, or restore the state root from a backup.", cause)
}

// fileDenied refuses a file in a root directory that was already opened.
func fileDenied(name string, cause error) error {
	return refuse(AccessDenied, name, "The operating system denied access to the state root's "+name+". It must be a file that belongs to you with mode 0600; check its owner and mode, and those of the state root, which must be 0700.", cause)
}

func refuse(reason, name, message string, cause error) error {
	return &controlfact.ControlFactError{ResourceKind: "root", FactKind: factKind, Name: name, ReasonCode: reason, NextAction: nextAction, OnlyWhole: true, Message: message, Cause: cause}
}
