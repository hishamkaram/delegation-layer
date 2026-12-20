// Package infrastructure is the fixture's supervisor journal.
package infrastructure

import (
	"example.test/fixture/internal/supervisor/infrastructure/internal/transactionread"
	"example.test/fixture/internal/taskdir"
)

type intentJournal struct{}

// putIntent is a registered IndependentNative owner that marks its root
// recheck raw, so a root identity verdict would survive a failed proof.
func (j *intentJournal) putIntent(tx *taskdir.ControlTransaction, recheck error) error {
	return tx.Independent(recheck) // want "proof/independent-mark taskdir.ControlTransaction).Independent referenced outside its owners: a fault survives a failed proof only where its owner marks it independent of the records read"
}

// Publish keeps both owners referenced.
func Publish(tx *taskdir.ControlTransaction, fault error) error {
	j := &intentJournal{}
	if err := (transactionread.Reader{}).LaunchContext(tx, fault); err != nil {
		return err
	}
	return j.putIntent(tx, fault)
}
