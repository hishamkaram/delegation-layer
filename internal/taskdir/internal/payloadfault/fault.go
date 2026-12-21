package payloadfault

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"golang.org/x/sys/unix"
)

// The parent outcome or seal was read. A missing or symlinked payload or
// raw file prevents validation of the evidence it names.
func Dependency(err error) error {
	if task.RecordAbsent(err) || errors.Is(err, unix.ELOOP) {
		return prooferr.Classify(task.ErrEvidenceFault, prooferr.RecordObservation(err))
	}
	return recordfault.Open(err)
}

func Read(err error) error {
	if prooferr.AllErrorCauses(err, recordfault.Native) {
		return err
	}
	return prooferr.Classify(task.ErrInvariantFault, err)
}
