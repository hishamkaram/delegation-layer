// Package authority holds authority fixtures.
package authority

import (
	"context"

	"example.test/fixture/internal/taskdir/filelease"

	"example.test/fixture/internal/pueue"
	"example.test/fixture/internal/taskdir"
	"example.test/fixture/internal/workspaces/description"
)

// acknowledge acknowledges private authority outside the gate owners.
func acknowledge(root string) error {
	return pueue.AcknowledgePrivateSubmissionAuthority(root) // want "authority/submission-ack pueue.AcknowledgePrivateSubmissionAuthority referenced outside its owners: private submission authority is acknowledged once per accepted gate"
}

// actOnPassive decides from a passive read.
func actOnPassive(ctx context.Context, dir *taskdir.ControlDir) error {
	return dir.ReadWithLock(ctx, taskdir.ObserveControlReads, func(*taskdir.ControlTransaction) error { return nil }) // want "authority/passive-reader taskdir.ObserveControlReads referenced outside its owners: a passive read proves nothing; only a named observer may use it"
}

// observeByMethodValue hands the passive reader on as a method value.
func observeByMethodValue(dir *taskdir.ControlDir) func(context.Context, func(*taskdir.ControlTransaction) error) error {
	return dir.TryObserve // want "authority/passive-reader taskdir.ControlDir).TryObserve referenced outside its owners: a passive read proves nothing; only a named observer may use it"
}

// mixedMode selects passive or proving reads like the registered mode
// selector, but is not registered.
func mixedMode(ctx context.Context, dir *taskdir.ControlDir, reading taskdir.ControlReading) error {
	if reading == taskdir.ObserveControlReads {
		return dir.TryObserve(ctx, func(*taskdir.ControlTransaction) error { return nil }) // want "authority/passive-reader taskdir.ControlDir).TryObserve referenced outside its owners: a passive read proves nothing; only a named observer may use it"
	}
	return dir.WithLock(ctx, func(*taskdir.ControlTransaction) error { return nil })
}

// actOnReport writes after a report-only read it may have acted on.
func actOnReport(ctx context.Context, dir *taskdir.ControlDir) error {
	if _, err := description.DescribeTask(ctx, dir); err != nil { // want "authority/acting-reader acting function uses report-only description.DescribeTask; it uses writer taskdir.ControlDir).WithLock"
		return err
	}
	return dir.WithLock(ctx, func(*taskdir.ControlTransaction) error { return nil })
}

// proveOnReport reads in proving mode and hands a report-only reader on.
func proveOnReport(ctx context.Context, dir *taskdir.ControlDir) (func(context.Context, *taskdir.ControlDir) error, error) {
	err := dir.TryRead(ctx, taskdir.ProveControlReads, func(*taskdir.ControlTransaction) error { return nil })
	return description.Describe, err // want "authority/acting-reader acting function uses report-only description.Describe; it reads in proving mode taskdir.ProveControlReads"
}

func bypassRootedOpen() {
	_ = filelease.OpenRooted           // want "authority/rooted-lease filelease.OpenRooted referenced outside its owners: only the Store binds a rooted lock to its verified path and fault hooks"
	_ = filelease.OpenExistingRooted() // want "authority/rooted-lease filelease.OpenExistingRooted referenced outside its owners: only the Store binds a rooted lock to its verified path and fault hooks"
	_ = filelease.OpenExclusiveProbe() // want "authority/probe-lease filelease.OpenExclusiveProbe referenced outside its owners: only the filesystem probe may omit lock initialization"
}
