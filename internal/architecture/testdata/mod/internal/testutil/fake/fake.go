// Package fake is a fixture test helper.
package fake

import (
	"example.test/fixture/internal/inspection"
	"example.test/fixture/internal/taskdir"
)

// Proven builds a fake proven value: allowed in a test package.
func Proven() taskdir.Durable[int] { return taskdir.DurableForTest(1) }

// Prepared eagerly prepares a submission: allowed in a test package.
func Prepared(td *taskdir.TaskDir) (*taskdir.SubmissionPermit, error) { return td.PrepareSubmission() }

// Claimed claims the inspection submission eagerly: allowed in a test package.
func Claimed(operation *inspection.Operation) error { return operation.ClaimSubmission() }
