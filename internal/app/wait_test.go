package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	waithuman "github.com/hishamkaram/delegation-layer/internal/app/taskwait/human"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskids"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/waitlifetime"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestWaitCLIRejectsInvalidInputBeforeOpeningState(t *testing.T) {
	missingRoot := filepath.Join(t.TempDir(), "missing")
	var stdout, stderr bytes.Buffer
	code := Run([]string{"wait", "--root", missingRoot, "--json", taskids.First, "invalid"}, &stdout, &stderr, Dependencies{})
	if code != 2 {
		t.Fatalf("invalid input exit=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
	if _, err := os.Stat(missingRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid wait created state: %v", err)
	}
}

func TestWaitReadsRealSealedTaskWithoutPublishingOrProbing(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	probe := filepath.Join(store.Root, ".probe")
	if err := os.Remove(probe); err != nil {
		t.Fatal(err)
	}
	marker := []byte("observation cannot probe")
	testfile.Write(t, probe, marker)
	result := waitTasks(Arguments{Values: commandinput.Values{Root: store.Root, WaitOptions: commandinput.WaitOptions{WaitTaskIDs: []string{td.TaskID}}}}, Dependencies{}.storeDependencies())
	if result.code != 3 || result.response.Wait == nil || result.response.Wait.Tasks[0].Ready {
		t.Fatalf("sealed task without closure became finished: %+v", result)
	}
	if _, err := os.Lstat(filepath.Join(td.Dir, "outcome.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("wait published a result: %v", err)
	}
	got, err := os.ReadFile(probe)
	if err != nil || string(got) != string(marker) {
		t.Fatalf("wait probed or changed state: %q, %v", got, err)
	}
	var human strings.Builder
	waithuman.WriteHuman(&human, result.response.Wait)
	if !strings.Contains(human.String(), td.TaskID) || !strings.Contains(human.String(), "publication=pending") {
		t.Fatalf("human wait dropped observation: %s", &human)
	}
}

func TestWaitReadsRealPublishedTaskWithUndeterminedLiveness(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	_, cleanupErr, collectErr := td.Collect(predicateref.FixturePredicateRef())
	if err := errors.Join(cleanupErr, collectErr); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run([]string{"wait", "--root", store.Root, "--watch", "0s", "--json", td.TaskID}, &stdout, &stderr, Dependencies{})
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("wait did not emit its JSON contract: %v stdout=%s stderr=%s", err, &stdout, &stderr)
	}
	if code != 0 || response.Command != "wait" || response.Wait == nil || !response.Wait.Satisfied || len(response.Wait.Tasks) != 1 {
		t.Fatalf("published task not ready through CLI: code=%d response=%+v stderr=%s", code, response, &stderr)
	}
	item := response.Wait.Tasks[0]
	if item.Publication != "committed" || item.Liveness != "undetermined" || !item.Ready {
		t.Fatalf("wait keyed completion on liveness: %+v", item)
	}
}

func TestWaitReadsCanonicalTimeoutWithoutPublishing(t *testing.T) {
	for _, test := range []struct {
		cause  string
		status string
		code   string
	}{{lifetimerecord.LifetimeTerminationBudget, "timed_out", "task_timed_out"}, {silencepolicy.StopCauseOutputSilence, "idle_timed_out", "task_idle_timed_out"}} {
		t.Run(test.status, func(t *testing.T) {
			store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
			t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
			waitlifetime.Close(t, td, test.cause)
			result := waitTasks(Arguments{Values: commandinput.Values{Root: store.Root, WaitOptions: commandinput.WaitOptions{WaitTaskIDs: []string{td.TaskID}}}}, Dependencies{}.storeDependencies())
			if result.code != 0 || !result.response.Wait.Satisfied {
				t.Fatalf("closed timeout not ready: %+v", result)
			}
			item := result.response.Wait.Tasks[0]
			if item.Status != test.status || item.Failure == nil || item.Failure.Code != test.code || item.Readiness != "closed_without_outcome" || item.Publication != "unknown" {
				t.Fatalf("timeout evidence changed: %+v", item)
			}
			if _, err := os.Stat(filepath.Join(td.Dir, "outcome.json")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("wait fabricated timeout publication: %v", err)
			}
		})
	}
}

func TestWaitReadsSettledNeverStartedTask(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	proven, _, err := td.FenceUnlaunchedTaskContext(t.Context())
	if err != nil || !proven {
		t.Fatalf("fixture fence=%t error=%v", proven, err)
	}
	result := waitTasks(Arguments{Values: commandinput.Values{Root: store.Root, WaitOptions: commandinput.WaitOptions{WaitTaskIDs: []string{td.TaskID}}}}, Dependencies{}.storeDependencies())
	if result.code != 0 || !result.response.Wait.Tasks[0].Ready || result.response.Wait.Tasks[0].Readiness != "never_started" {
		t.Fatalf("never-started turn not ready: %+v", result)
	}
	for _, name := range []string{"provider.start", "provider.exit", "outcome.json"} {
		if _, err = os.Stat(filepath.Join(td.Dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("wait created %s: %v", name, err)
		}
	}
}

func TestWaitMissingRootDoesNotInitializeIt(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	result := waitTasks(Arguments{Values: commandinput.Values{Root: root, WaitOptions: commandinput.WaitOptions{WaitTaskIDs: []string{taskids.First}}}}, Dependencies{}.storeDependencies())
	if result.code != 1 || result.response.Failure == nil || result.response.Failure.Code != "task_not_found" {
		t.Fatalf("missing root classification: %+v", result)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("wait initialized missing root: %v", err)
	}
}
