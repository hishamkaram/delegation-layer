// Package transactionread is the fixture launch reader.
package transactionread

import "example.test/fixture/internal/taskdir"

type Reader struct{}

// LaunchContext is the corrected twin: a registered
// IndependentNative owner marking only the native fault.
func (Reader) LaunchContext(tx *taskdir.ControlTransaction, read error) error {
	return tx.IndependentNative(read)
}
