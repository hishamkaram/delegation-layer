package prooferr_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

type causeJoinError struct {
	causes []error
}

func (joined causeJoinError) Error() string { return "joined causes" }

func (joined causeJoinError) Unwrap() []error { return joined.causes }

func TestAllErrorCauses(t *testing.T) {
	accepted := errors.New("accepted")
	rejected := errors.New("rejected")
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil"},
		{name: "matching leaf", err: accepted, want: true},
		{name: "different leaf", err: rejected},
		{name: "wrapped leaf", err: fmt.Errorf("wrapped: %w", accepted), want: true},
		{name: "matching join", err: errors.Join(accepted, accepted), want: true},
		{name: "mixed join", err: errors.Join(accepted, rejected)},
		{name: "wrapped matching join", err: fmt.Errorf("wrapped: %w", errors.Join(accepted, accepted)), want: true},
		{name: "nested mixed join", err: errors.Join(accepted, fmt.Errorf("nested: %w", errors.Join(accepted, rejected)))},
		{name: "nil standard join", err: errors.Join(nil, nil)},
		{name: "empty join", err: causeJoinError{causes: []error{}}},
		{name: "nil join causes", err: causeJoinError{}},
		{name: "join with nil child", err: causeJoinError{causes: []error{accepted, nil}}},
		{name: "join with empty child", err: errors.Join(accepted, causeJoinError{})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := prooferr.AllErrorCauses(tc.err, func(err error) bool { return errors.Is(err, accepted) })
			if got != tc.want {
				t.Fatalf("all causes match = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestAllErrorCausesPassesOnlyLeavesToPredicate(t *testing.T) {
	first, second := errors.New("first"), errors.New("second")
	joined := errors.Join(fmt.Errorf("wrapped: %w", first), second)
	var visited []error
	if !prooferr.AllErrorCauses(joined, func(err error) bool {
		visited = append(visited, err)
		return true
	}) {
		t.Fatal("matching leaves rejected")
	}
	if len(visited) != 2 || !errors.Is(visited[0], first) || !errors.Is(visited[1], second) ||
		errors.Unwrap(visited[0]) != nil || errors.Unwrap(visited[1]) != nil {
		t.Fatalf("predicate received wrappers or lost leaf order: %v", visited)
	}
}

func TestAllErrorCausesDoesNotEvaluateAbsentCauses(t *testing.T) {
	for _, err := range []error{nil, causeJoinError{}} {
		if prooferr.AllErrorCauses(err, nil) {
			t.Fatal("an absent cause matched")
		}
	}
}

func TestContextInterruptionOnly(t *testing.T) {
	for _, err := range []error{
		context.Canceled,
		context.DeadlineExceeded,
		fmt.Errorf("read: %w", context.Canceled),
		errors.Join(context.Canceled, fmt.Errorf("pin: %w", context.DeadlineExceeded)),
	} {
		if !prooferr.ContextInterruptionOnly(err) {
			t.Fatalf("%v was not a pure interruption", err)
		}
	}
	for _, err := range []error{
		nil,
		causeJoinError{},
		errors.New("disk fault"),
		errors.Join(context.Canceled, errors.New("disk fault")),
		fmt.Errorf("%w: %w", task.ErrEvidenceFault, context.Canceled),
		errors.Join(taskfault.ErrIdentityMismatch, context.DeadlineExceeded),
	} {
		if prooferr.ContextInterruptionOnly(err) {
			t.Fatalf("%v was treated as a pure interruption", err)
		}
	}
}

// Readers add a class to a cause on its way up. Only that class is set aside.
func TestExplainsBelowClassesIgnoresOnlyAClassBesideItsCause(t *testing.T) {
	part, class, outer := errors.New("part"), errors.New("class"), errors.New("outer class")
	read := prooferr.Classify(class, part)
	for name, test := range map[string]struct {
		whole error
		below bool
		plain bool
	}{
		"the part alone":            {part, true, true},
		"one class":                 {read, true, false},
		"two classes and detail":    {prooferr.Classify(outer, fmt.Errorf("read: %w", read)), true, false},
		"another fault":             {errors.Join(read, errors.New("close")), false, false},
		"another classified fault":  {errors.Join(read, prooferr.Classify(class, errors.New("close"))), false, false},
		"a class that stands alone": {errors.Join(part, class), false, false},
		"a class with its detail":   {prooferr.Classify(fmt.Errorf("%w: detail", class), part), true, false},
		"only a class":              {prooferr.Classify(class), false, false},
		"no error":                  {nil, false, false},
	} {
		if got := prooferr.ExplainsBelowClasses(part, test.whole); got != test.below {
			t.Errorf("%s: below classes %t", name, got)
		}
		if got := prooferr.Explains(part, test.whole); got != test.plain {
			t.Errorf("%s: explains %t", name, got)
		}
	}
}
