package claimfailure

import (
	"errors"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func Exit(err error, already error, code int) int {
	fmt.Fprintln(os.Stderr, err)
	// A failed proof decides no other class, so it is checked first.
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		return 13
	}
	if prooferr.DecisionIs(err, already) || errors.Is(err, task.ErrLockBusy) {
		return code
	}
	if prooferr.DecisionIs(err, task.ErrPermitAlreadyUsed) {
		return 12
	}
	return 1
}
