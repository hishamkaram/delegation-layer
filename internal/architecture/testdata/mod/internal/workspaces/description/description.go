// Package description holds registered observers.
package description

import (
	"context"

	"example.test/fixture/internal/taskdir"
)

// Describe is a registered report-only observer that writes.
func Describe(ctx context.Context, dir *taskdir.ControlDir) error {
	if err := dir.TryObserve(ctx, func(*taskdir.ControlTransaction) error { return nil }); err != nil {
		return err
	}
	return dir.WithLock(ctx, func(*taskdir.ControlTransaction) error { return nil }) // want "authority/report-only report-only function uses writer taskdir.ControlDir).WithLock"
}

// DescribeTask is a registered observer: it reads passively and waits for
// a report lock, keeping ordinary report results.
func DescribeTask(ctx context.Context, dir *taskdir.ControlDir) (bool, error) {
	var found bool
	// A callback named before its observing call still keeps its result.
	read := func(*taskdir.ControlTransaction) error {
		found = false
		return nil
	}
	if err := dir.TryObserve(ctx, read); err != nil {
		return false, err
	}
	err := dir.ReadWithLock(ctx, taskdir.ObserveControlReads, func(*taskdir.ControlTransaction) error {
		found = true
		return nil
	})
	if err != nil {
		return false, err
	}
	// An aliased mode-taking read in the observing mode observes.
	run := dir.ReadWithLock
	err = run(ctx, taskdir.ObserveControlReads, func(*taskdir.ControlTransaction) error { return nil })
	return found, err
}

// DescribeLatestUse is a registered observer that lets its caller choose a
// proving read.
func DescribeLatestUse(ctx context.Context, dir *taskdir.ControlDir, reading taskdir.ControlReading) error {
	run := dir.ReadWithLock
	if err := run(ctx, 0, func(*taskdir.ControlTransaction) error { return nil }); err != nil { // want "authority/report-only report-only function reads in a caller-selected mode through taskdir.ControlDir).ReadWithLock"
		return err
	}
	return dir.TryRead(ctx, reading, func(*taskdir.ControlTransaction) error { return nil }) // want "authority/report-only report-only function reads in a caller-selected mode through taskdir.ControlDir).TryRead"
}
