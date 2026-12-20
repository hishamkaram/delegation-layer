// Package task owns the fixture's task record sentinels.
package task

import (
	"errors"
	"io/fs"

	"example.test/fixture/internal/task/prooferr"
	"example.test/fixture/internal/task/recordfault"
)

var (
	ErrRequestConflict = errors.New("request conflict")
	ErrEvidenceFault   = prooferr.NewVerdict("evidence fault")
	// ErrUnlistedVerdict is a new sentinel the registry does not list.
	ErrUnlistedVerdict = errors.New("unlisted verdict")
)

// RecordAbsent decides absence only without uncertainty.
func RecordAbsent(err error) bool {
	return !errors.Is(err, prooferr.ErrUncertainDurability) && errors.Is(err, fs.ErrNotExist)
}

// Global is a caller-owned destination in another package.
var Global string

// ErrLockBusy is deliberately marked despite being a resource condition.
var ErrLockBusy = prooferr.NewVerdict("lock busy")

type unmarkedRefusal struct{}

func (unmarkedRefusal) Error() string        { return "unmarked" }
func (unmarkedRefusal) Is(target error) bool { return target == recordfault.ErrIdentityMismatch }

type markedRefusal struct{}

func (*markedRefusal) Error() string        { return "marked" }
func (*markedRefusal) DurabilityVerdict()   {}
func (*markedRefusal) Is(target error) bool { return recordfault.ErrIdentityMismatch == target }

// Erasing the concrete type must not conceal a marked initializer.
var ErrInvalidPermit error = prooferr.NewVerdict("invalid permit")

var ExportedVerdicts = []error{ErrEvidenceFault}

var ErrStageCleanup = error(prooferr.NewVerdict("stage cleanup"))

type pointerRefusal struct{}

func (*pointerRefusal) Error() string       { return "unmarked pointer" }
func (pointerRefusal) Is(target error) bool { return error(target) == recordfault.ErrIdentityMismatch }

type markedPointerRefusal struct{}

func (*markedPointerRefusal) Error() string       { return "marked pointer" }
func (*markedPointerRefusal) DurabilityVerdict()  {}
func (markedPointerRefusal) Is(target error) bool { return target == recordfault.ErrIdentityMismatch }
