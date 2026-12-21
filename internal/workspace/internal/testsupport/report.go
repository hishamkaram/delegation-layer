package testsupport

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
)

// ControlRecordNames lists a journal's names under its lease without proving them.
func ControlRecordNames(ctx context.Context, control *taskdir.ControlDir) ([]string, error) {
	return wrecord.ReadValue(ctx, control, taskdir.ObserveControlReads, func(tx *taskdir.ControlTransaction) ([]string, error) {
		return tx.RecordNames()
	})
}

// RequireEveryWriterRefuses calls each exported method of view that is not a
// report method with zero arguments. The guard is a writer's first step, so
// each must refuse with ErrReportHandle before it looks at an argument, and
// none may leave a record. A writer added without the guard fails here.
func RequireEveryWriterRefuses(t *testing.T, view any, control *taskdir.ControlDir, reportMethods []string, promoted reflect.Type) {
	t.Helper()
	before, err := ControlRecordNames(t.Context(), control)
	if err != nil {
		t.Fatal(err)
	}
	value := reflect.ValueOf(view)
	writers := 0
	for index := range value.NumMethod() {
		method := value.Type().Method(index)
		if slices.Contains(reportMethods, method.Name) {
			continue
		}
		if promoted != nil {
			if _, inherited := promoted.MethodByName(method.Name); inherited {
				continue
			}
		}
		writers++
		requireRefusal(t, method.Name, value.Method(index).Call(zeroArguments(t, method.Type)))
	}
	if writers == 0 {
		t.Fatal("no record writer was exercised")
	}
	after, err := ControlRecordNames(t.Context(), control)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(before, after) {
		t.Fatalf("refused writers changed the journal: %v -> %v", before, after)
	}
}

// zeroArguments builds a method's arguments after its receiver: the test
// context and the zero value of everything else.
func zeroArguments(t *testing.T, method reflect.Type) []reflect.Value {
	t.Helper()
	arguments := make([]reflect.Value, 0, method.NumIn()-1)
	for parameter := 1; parameter < method.NumIn(); parameter++ {
		kind := method.In(parameter)
		if kind == reflect.TypeFor[context.Context]() {
			arguments = append(arguments, reflect.ValueOf(t.Context()))
			continue
		}
		arguments = append(arguments, reflect.Zero(kind))
	}
	return arguments
}

// requireRefusal checks one writer's results: ErrReportHandle and nothing else.
func requireRefusal(t *testing.T, name string, results []reflect.Value) {
	t.Helper()
	refusal, isError := results[len(results)-1].Interface().(error)
	if !isError || !errors.Is(refusal, wrecord.ErrReportHandle) || !errors.Is(refusal, task.ErrInvalidPermit) {
		t.Errorf("%s through a report handle = %v, want ErrReportHandle", name, refusal)
	}
	for _, result := range results[:len(results)-1] {
		if !result.IsZero() {
			t.Errorf("%s through a report handle returned %v beside its refusal", name, result)
		}
	}
}
