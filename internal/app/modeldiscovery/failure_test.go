package modeldiscovery

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	modelfixture "github.com/hishamkaram/delegation-layer/internal/app/modeldiscovery/testsupport"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
	opencodemodels "github.com/hishamkaram/delegation-layer/internal/provider/opencode/models"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"

	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
)

func TestJoinCloseFailureKeepsPrimaryStageAndCauses(t *testing.T) {
	closeCause := fmt.Errorf("close %s: %w", modelfixture.Canary, errors.New("descriptor busy"))
	primary := admissionfailure.WithStage("start-supervisor", errors.Join(queueprotocol.ErrPrivateSupervisorMigrationRequired, errors.New("probe failed")))

	joined := JoinCloseFailure(primary, "close-supervisor", closeCause)
	failure := dispatchfailure.Classify(joined, "not_created")
	if failure.Stage != "start-supervisor" || failure.Code != "supervisor_upgrade_required" || failure.NextAction != "run_supervisor_migrate" {
		t.Fatalf("a close error replaced the primary failure: %+v", failure)
	}
	if !errors.Is(joined, queueprotocol.ErrPrivateSupervisorMigrationRequired) || !errors.Is(joined, closeCause) {
		t.Fatalf("join dropped a cause: %v", joined)
	}
	if message := modelDiscoveryPublicError(joined, failure); strings.Contains(message, modelfixture.Canary) {
		t.Fatalf("public message exposed the close cause: %q", message)
	}
}

func TestJoinCloseFailureAloneIsClassifiedByItsCloseStage(t *testing.T) {
	closeCause := errors.New("lock busy")
	for _, stage := range []string{"close-supervisor", "close-state"} {
		failure := dispatchfailure.Classify(JoinCloseFailure(nil, stage, closeCause), "not_created")
		if failure.Stage != stage || failure.NextAction != "stop_and_report" {
			t.Fatalf("%s fault lost its stage: %+v", stage, failure)
		}
	}
	if err := JoinCloseFailure(nil, "close-state", nil); err != nil {
		t.Fatalf("successful close produced an error: %v", err)
	}
}

func TestModelsInspectionFailureCarriesBoundedContext(t *testing.T) {
	taskID := strings.Repeat("a", 32)
	err := admissionfailure.WithStage("inspect-provider", admissionfailure.WithInspectionFailureContext(
		errors.Join(inspectioncontract.ErrAdmissionExpired, fmt.Errorf("%s /private/user/state/inspections/%s", modelfixture.Canary, taskID)),
		taskID, time.Now().Add(-time.Second),
	))
	failure := dispatchfailure.Classify(err, "not_created")
	catalog, exit := modelDiscoveryFailureCatalog(err, failure)
	response := Response{SchemaVersion: commandoutput.SchemaVersion, Command: "models", Provider: "fixture:test", ModelCatalog: catalog, Failure: &failure, Error: modelDiscoveryPublicError(err, failure)}
	if exit != 1 || catalog.Status != "failed" || catalog.ReasonCode != "discovery_timeout" {
		t.Fatalf("inspection deadline changed the catalog contract: exit=%d %+v", exit, catalog)
	}
	if failure.Stage != "inspect-provider" || failure.Code != "provider_preflight_failed" || failure.Inspection == nil ||
		failure.Inspection.Class != "admission_deadline_expired" || failure.Inspection.DeadlineState != "expired" || failure.Inspection.JournalTaskID != taskID {
		t.Fatalf("inspection failure lost bounded context: %+v inspection=%+v", failure, failure.Inspection)
	}
	data, human := encodeModelsResponses(t, response)
	for _, output := range []string{data, human} {
		if strings.Contains(output, modelfixture.Canary) || strings.Contains(output, "/private/") {
			t.Fatalf("inspection output exposed raw cause: %s", output)
		}
	}
	if !strings.Contains(human, "inspection: admission_deadline_expired (deadline: expired)\n") {
		t.Fatalf("human output lacks inspection context:\n%s", human)
	}
}

func encodeModelsResponses(t *testing.T, response Response) (jsonText, human string) {
	t.Helper()
	data, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	var buffer bytes.Buffer
	if err = writeModelsHuman(&buffer, response); err != nil {
		t.Fatal(err)
	}
	return string(data), buffer.String()
}

func TestModelsSuccessCarriesNoFailureFields(t *testing.T) {
	response := Response{
		SchemaVersion: commandoutput.SchemaVersion, Command: "models", Provider: "fixture:test",
		ModelCatalog: providermodels.ModelCatalog{Status: "available", ReasonCode: "ok", Complete: true, Source: "fixture", Models: []providermodels.ModelInfo{}},
	}
	data, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"failure"`, `"error"`} {
		if strings.Contains(string(data), key) {
			t.Fatalf("success response carries %s: %s", key, data)
		}
	}
	var human bytes.Buffer
	if err = writeModelsHuman(&human, response); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(human.String(), "failure:") || strings.Contains(human.String(), "error:") {
		t.Fatalf("success human output carries failure lines:\n%s", human.String())
	}
}

// The expected text is spelled out so a change to a shared message is a visible
// contract change, not a silent follow-the-helper update.
func TestModelsGenericFailureUsesNeutralMessage(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		code string
		want string
	}{
		{name: "unmapped stage", err: admissionfailure.WithStage("open-state", fmt.Errorf("%s: %w", modelfixture.Canary, errors.New("state busy"))), code: "dispatch_failed", want: "Delegate could not complete the operation. Report this failure with its stage, which names the step that failed."},
		{name: "provider preparation", err: admissionfailure.WithStage("prepare-provider", fmt.Errorf("%s: %w", modelfixture.Canary, errors.New("rejected"))), code: "provider_preparation_failed", want: "Delegate could not prepare the selected provider. Run delegate preflight --provider ID with the same options; if it shows no refusal, report this failure with its stage."},
	} {
		t.Run(test.name, func(t *testing.T) {
			failure := dispatchfailure.Classify(test.err, "not_created")
			catalog, exit := modelDiscoveryFailureCatalog(test.err, failure)
			response := Response{SchemaVersion: commandoutput.SchemaVersion, Command: "models", Provider: "fixture:test", ModelCatalog: catalog, Failure: &failure, Error: modelDiscoveryPublicError(test.err, failure)}
			if failure.Code != test.code || response.Error != test.want {
				t.Fatalf("failure = %+v error = %q, want code %s and %q", failure, response.Error, test.code, test.want)
			}
			if exit != 1 || catalog.Status != "failed" || catalog.ReasonCode != "discovery_failed" || catalog.Source != "none" {
				t.Fatalf("generic failure changed the catalog contract: exit=%d %+v", exit, catalog)
			}
			assertNeutralModelsOutput(t, response, test.want)
		})
	}
}

func assertNeutralModelsOutput(t *testing.T, response Response, want string) {
	t.Helper()
	data, human := encodeModelsResponses(t, response)
	if !strings.Contains(data, `"error":"`+want+`"`) || !strings.Contains(human, "error: "+want+"\n") {
		t.Fatalf("neutral message missing:\n%s\n%s", data, human)
	}
	for _, output := range []string{data, human} {
		if strings.Contains(output, modelfixture.Canary) || strings.Contains(output, "dispatch.") {
			t.Fatalf("output leaked a cause or the command-specific text: %s", output)
		}
	}
}

func TestModelsNativeCommandFailureExplainsUnsuccessfulResult(t *testing.T) {
	script := filepath.Join(t.TempDir(), "catalog-fixture")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' '"+modelfixture.Canary+"' >&2\nexit 17\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	// The fixed fixture has no external work and Output joins its exit.
	command := exec.Command(script)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	stdout, runErr := command.Output()
	var exitErr *exec.ExitError
	if !errors.As(runErr, &exitErr) || exitErr.ExitCode() != 17 || !strings.Contains(stderr.String(), modelfixture.Canary) {
		t.Fatalf("catalog fixture did not produce the opaque failed result: %v, stderr=%q", runErr, &stderr)
	}
	catalog, err := opencodemodels.ModelDiscovery().Project(stdout, stderr.Bytes(), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	response := Response{
		SchemaVersion: commandoutput.SchemaVersion, Command: "models", Provider: "opencode:run",
		ObservedAt: "2026-12-05T00:00:00Z", ModelCatalog: catalog,
	}
	data, human := encodeModelsResponses(t, response)
	const wantJSON = `{"schema_version":1,"command":"models","provider":"opencode:run","observed_at":"2026-12-05T00:00:00Z","status":"failed","reason_code":"native_command_failed","complete":false,"source":"opencode models --standalone","models":[],"efforts":null}`
	if data != wantJSON {
		t.Fatalf("failed catalog JSON changed: got %s, want %s", data, wantJSON)
	}
	for _, text := range []string{"opencode models --standalone", "started and returned an unsuccessful process result", "child exit and cause are unavailable"} {
		if !strings.Contains(human, text) {
			t.Fatalf("human output lacks %q:\n%s", text, human)
		}
	}
	for _, text := range []string{modelfixture.Canary, "17", "authentication"} {
		if strings.Contains(human, text) {
			t.Fatalf("human output exposed or inferred %q:\n%s", text, human)
		}
	}
}
