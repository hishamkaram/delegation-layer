// Package remote is the fixture's remote reference.
package remote

import (
	"errors"

	"example.test/fixture/internal/remote/protocol"

	"example.test/fixture/internal/taskdir"
)

// readAdmissionRecords is the registered owner of an independent mark.
func readAdmissionRecords(tx *taskdir.ControlTransaction) error {
	if err := tx.Read("send.json", new(string)); err != nil {
		return errors.Join(tx.Independent(protocol.ErrAcceptanceUnknown), err)
	}
	return nil
}

// ReadAdmission keeps readAdmissionRecords referenced.
func ReadAdmission(tx *taskdir.ControlTransaction) error { return readAdmissionRecords(tx) }

// readIntent marks a record read's failure independent without being an owner.
func readIntent(tx *taskdir.ControlTransaction) error {
	if err := tx.Read("intent.json", new(string)); err != nil {
		return errors.Join(tx.Independent(protocol.ErrAcceptanceUnknown), err) // want "proof/independent-mark taskdir.ControlTransaction).Independent referenced outside its owners: a fault survives a failed proof only where its owner marks it independent of the records read"
	}
	return nil
}

// ReadIntent keeps readIntent referenced.
func ReadIntent(tx *taskdir.ControlTransaction) error { return readIntent(tx) }
