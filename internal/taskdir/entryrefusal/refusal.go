// Package entryrefusal names a state root entry that Delegate cannot place. An
// entry it cannot place might be hidden work, so the folder's reader refuses
// the whole folder. The reader applies this package once, so every command
// reports the same entry with the same advice.
package entryrefusal

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/privatefile"

	"golang.org/x/sys/unix"
)

// Reason codes of a refused entry. Programs read them as the control fact's
// reason_code. Each asks the reader for a different step.
const (
	// Unexpected entries are of a kind that Delegate never creates there.
	Unexpected = "state_entry_unexpected"
	// Unsafe entries are of the right kind, with the wrong owner or mode.
	Unsafe = "state_entry_unsafe"
	// Unreadable entries could not be checked at all.
	Unreadable = "state_entry_unreadable"
)

const (
	resourceKind = "root"
	factKind     = "evidence"
	nextAction   = "check_root"
	// nameLimit bounds the escaped name of one entry. With its folder it stays
	// below the 256 bytes that an upgrade report can carry.
	nameLimit = 160

	moveAdvice = " It could hide work, so Delegate did not skip it. If Delegate did not make it, move it out of the state root; otherwise keep it and report it."
	modeAdvice = " Check its owner, then run chmod 700 on it."
)

// Entry is one name in a folder of the state root.
type Entry struct {
	RootID string
	// Folder is the folder's path in the state root, such as "tasks".
	Folder string
	// Kind says in words what the folder holds, such as "task".
	Kind string
	Name string
}

// Unexpected refuses an entry that Delegate cannot have created in the folder.
func (e Entry) Unexpected(cause error) error {
	return e.refuse(Unexpected, "The state root has an unexpected "+e.title()+" at "+e.path()+"."+moveAdvice, cause)
}

// Unreadable refuses an entry whose type could not be read.
func (e Entry) Unreadable(cause error) error {
	return e.refuse(Unreadable, "Delegate could not check the "+e.title()+" at "+e.path()+" in the state root. Check access to the state root and its disk, then run the command again.", cause)
}

// Unopened refuses an entry that did not open as a private directory.
func (e Entry) Unopened(err error) error {
	switch reasonOf(err) {
	case Unsafe:
		return e.refuse(Unsafe, "Delegate refuses the "+e.title()+" at "+e.path()+" in the state root: it must be a directory that belongs to you with mode 0700."+modeAdvice, err)
	case Unexpected:
		return e.Unexpected(err)
	}
	return e.Unreadable(err)
}

// Folder names the folder itself when it did not open as a private directory.
// err is the folder's own failure. One above it, such as an unsafe state root,
// says nothing about the folder.
func Folder(rootID, folder string, err error) error {
	if undecided(err) {
		return err
	}
	switch reasonOf(err) {
	case Unsafe:
		return refuse(rootID, folder, Unsafe, "Delegate refuses the state root's "+folder+" folder: it must belong to you with mode 0700."+modeAdvice, err)
	case Unexpected:
		return refuse(rootID, folder, Unexpected, "The state root's "+folder+" is not a directory."+moveAdvice, err)
	}
	return refuse(rootID, folder, Unreadable, "Delegate could not open the state root's "+folder+" folder. Check access to it and its disk, then run the command again.", err)
}

// reasonOf tells an entry of the wrong kind from one with an unsafe owner or
// mode. Every other failure to open it leaves the entry unchecked.
func reasonOf(err error) string {
	if metadata, unsafe := privatefile.UnsafeOnly(err); unsafe {
		if metadata.WrongType {
			return Unexpected
		}
		return Unsafe
	}
	if prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, unix.ENOTDIR) || errors.Is(cause, unix.ELOOP) }) {
		return Unexpected
	}
	return Unreadable
}

// Reported restores a refusal that another process sent as plain facts. They
// carry no text, so the advice is written again from the reason and the path.
func Reported(rootID, name, reason string) error {
	message := "Delegate could not check " + name + " in the state root. Check access to it and its disk, then run the command again."
	switch reason {
	case Unexpected:
		message = "The state root has something unexpected at " + name + "." + moveAdvice
	case Unsafe:
		message = "Delegate refuses " + name + " in the state root: it must be a directory that belongs to you with mode 0700." + modeAdvice
	}
	return refuse(rootID, name, reason, message, nil)
}

// IsReason reports whether a public reason code is one of this package's.
func IsReason(code string) bool {
	return code == Unexpected || code == Unsafe || code == Unreadable
}

// Of returns the refusal when it explains the whole error. Another fault
// joined beside it keeps the caller's own classification, because correcting
// the entry would not be enough.
func Of(err error) *controlfact.ControlFactError {
	var fact *controlfact.ControlFactError
	if !errors.As(err, &fact) || !IsReason(fact.ReasonCode) || !prooferr.ExplainsBelowClasses(fact, err) {
		return nil
	}
	return fact
}

func (e Entry) title() string { return e.Kind + ` entry "` + e.escaped() + `"` }

func (e Entry) path() string { return e.Folder + "/" + e.escaped() }

func (e Entry) refuse(reason, message string, cause error) error {
	if undecided(cause) {
		return cause
	}
	return refuse(e.RootID, e.path(), reason, message, cause)
}

// undecided leaves interruptions and failed proofs to their own classes.
func undecided(err error) bool {
	return prooferr.ContextInterruptionOnly(err) || errors.Is(err, prooferr.ErrUncertainDurability)
}

func refuse(rootID, name, reason, message string, cause error) error {
	return &controlfact.ControlFactError{
		ResourceKind: resourceKind, ResourceID: rootID, FactKind: factKind, Name: name, ReasonCode: reason, NextAction: nextAction,
		OnlyWhole: true, Message: message, Cause: prooferr.Classify(task.ErrEvidenceFault, cause),
	}
}

// escaped shows the name without control or other unprintable characters. A
// name that is too long to report is cut between two characters.
func (e Entry) escaped() string {
	var shown strings.Builder
	for rest := e.Name; rest != ""; {
		_, size := utf8.DecodeRuneInString(rest)
		quoted := strconv.Quote(rest[:size])
		character := quoted[1 : len(quoted)-1]
		if shown.Len()+len(character) > nameLimit {
			shown.WriteString("...")
			break
		}
		shown.WriteString(character)
		rest = rest[size:]
	}
	return shown.String()
}
