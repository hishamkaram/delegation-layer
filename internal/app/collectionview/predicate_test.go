package collectionview_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

type failingInterpreter struct {
	err error
}

func (failingInterpreter) Reference() predicateref.PredicateRef {
	return predicateref.FixturePredicateRef()
}

func (f failingInterpreter) Evaluate(predicate.Input, predicate.Evidence, io.Writer) (taskinterpretation.Interpretation, error) {
	return taskinterpretation.Interpretation{}, f.err
}

func TestCollectPredicateFailuresRemainOperationalErrors(t *testing.T) {
	errInjectedPredicate := errors.New("predicate evaluation failed")
	tests := []struct {
		name   string
		deps   app.Dependencies
		wantIn error
	}{
		{
			name: "unknown registry",
			deps: app.Dependencies{PredicateRegistry: func() predicate.Registry {
				registry, err := predicate.New()
				if err != nil {
					panic(err)
				}
				return registry
			}},
			wantIn: task.ErrIncompatiblePredicate,
		},
		{
			name: "interpreter failure",
			deps: app.Dependencies{PredicateRegistry: func() predicate.Registry {
				registry, err := predicate.New(failingInterpreter{err: errInjectedPredicate})
				if err != nil {
					panic(err)
				}
				return registry
			}},
			wantIn: errInjectedPredicate,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store, td, req := lifecyclefixture.NewAppTestTask(t, true)
			defer lifecyclefixture.CloseAppTestTask(t, store, td)

			var stdout, stderr bytes.Buffer
			code := app.Run([]string{"collect", req.TaskID, "--root", store.Root, "--json"}, &stdout, &stderr, test.deps)
			if code != 1 {
				t.Fatalf("collect exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
			}
			var response controlresponse.Envelope
			if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(response.Error, test.wantIn.Error()) {
				t.Fatalf("predicate failure missing from response: %+v", response)
			}
			if response.Publication != task.PublicationPending.String() {
				t.Fatalf("collect lost independently observed pending state: %+v", response)
			}
		})
	}
}
