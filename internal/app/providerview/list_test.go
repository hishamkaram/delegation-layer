package providerview_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	outputfixture "github.com/hishamkaram/delegation-layer/internal/app/output/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/providerview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

func TestProvidersJSONIsBoundedDeterministicAndDoesNotUseTaskFields(t *testing.T) {
	var first, second bytes.Buffer
	if code := app.Run([]string{"providers", "--json"}, &first, &bytes.Buffer{}, app.Dependencies{}); code != 0 {
		t.Fatalf("providers failed: code=%d output=%q", code, first.String())
	}
	if code := app.Run([]string{"providers", "--json"}, &second, &bytes.Buffer{}, app.Dependencies{}); code != 0 {
		t.Fatalf("second providers call failed: code=%d output=%q", code, second.String())
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatalf("discovery output changed between calls:\n%s\n%s", first.String(), second.String())
	}
	if first.Len() > commandoutput.MaxJSONResponseBytes {
		t.Fatalf("discovery response exceeded bound: %d", first.Len())
	}
	var decoded providerview.Response
	if err := json.Unmarshal(first.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	assertNativeProviderMetadata(t, decoded)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(first.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"admission", "liveness", "publication", "task_id", "supervisor"} {
		if _, found := fields[forbidden]; found {
			t.Fatalf("discovery response contains task field %q: %s", forbidden, first.String())
		}
	}
}

func assertNativeProviderMetadata(t *testing.T, response providerview.Response) {
	t.Helper()
	expectedIDs := []string{"antigravity:print", "ccr:print", "claude:print", "codex:exec", "codex:review", "opencode:run", "pi:json"}
	expectedReadOnly := map[string]providercontract.ReadOnlyCapability{
		"antigravity:print": {Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
		"ccr:print":         {Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
		"claude:print":      {Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
		"codex:exec":        {Supported: true, Mechanism: providercontract.ReadOnlyNativeSandbox, Containment: providercontract.ReadOnlyProviderOwned},
		"codex:review":      {Supported: true, Mechanism: providercontract.ReadOnlyNativeSandbox, Containment: providercontract.ReadOnlyProviderOwned},
		"opencode:run":      {Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
		"pi:json":           {Supported: true, Mechanism: providercontract.ReadOnlyToolAllowlist, Containment: providercontract.ReadOnlyProviderOwned},
	}
	if response.SchemaVersion != commandoutput.SchemaVersion || len(response.Providers) != len(expectedIDs) {
		t.Fatalf("unexpected compiled provider metadata: %+v", response)
	}
	for index, expectedID := range expectedIDs {
		description := response.Providers[index]
		if description.ID != expectedID {
			t.Fatalf("provider at index %d: got %s, want %s", index, description.ID, expectedID)
		}
		if len(description.SupportedModes) == 0 {
			t.Fatalf("supported mode metadata missing: %+v", description)
		}
		// Mirrors the catalog rule: a help command or flag requirements must name
		// an inspectable capability. OpenCode ACP has a help command and no flag.
		if len(description.Runtime.RequiredFlags) == 0 && len(description.Runtime.HelpArgs) == 0 {
			t.Fatalf("runtime capability metadata missing: %+v", description)
		}
		if description.ID != "codex:review" && description.Continuation != providercontract.ContinuationNative {
			t.Fatalf("continuation metadata missing: %+v", description)
		}
		if description.ID == "codex:review" && description.Continuation != providercontract.ContinuationUnsupported {
			t.Fatalf("review continuation metadata incorrect: %+v", description)
		}
		if got, want := description.ReadOnly, expectedReadOnly[expectedID]; got != want {
			t.Fatalf("read-only metadata for %s=%+v, want %+v", expectedID, got, want)
		}
	}
}

func TestProvidersWriterFailureIsReturned(t *testing.T) {
	want := errors.New("discovery writer failed")
	if code := providerview.Run(true, outputfixture.ErrorWriter{Err: want}, &bytes.Buffer{}, nativecatalog.New()); code != 1 {
		t.Fatalf("writer failure exit=%d, want 1", code)
	}
}

func TestProvidersRejectsInvalidArgumentsBeforeDiscovery(t *testing.T) {
	for _, args := range [][]string{{"providers", "extra"}, {"providers", "--unknown"}} {
		t.Run(strings.Join(args[1:], "-"), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := app.Run(args, &stdout, &stderr, app.Dependencies{}); code != 2 {
				t.Fatalf("invalid providers args exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
			}
			if stdout.Len() != 0 || !strings.Contains(stderr.String(), "Usage: delegate") {
				t.Fatalf("invalid providers args had wrong streams: stdout=%q stderr=%q", stdout.String(), stderr.String())
			}
		})
	}
}

func TestProvidersDoesNotRequireCurrentProviderEnvironment(t *testing.T) {
	t.Setenv("HOME", filepath.Join(t.TempDir(), "missing-home"))
	var stdout bytes.Buffer
	if code := app.Run([]string{"providers", "--json"}, &stdout, &bytes.Buffer{}, app.Dependencies{}); code != 0 {
		t.Fatalf("discovery depended on current environment: code=%d output=%q", code, stdout.String())
	}
}

func TestDispatchUnsupportedOptionRefusesBeforeSupervisorBinding(t *testing.T) {
	registration, lookupErr := nativecatalog.New().Lookup("antigravity:print")
	if lookupErr != nil {
		t.Fatal(lookupErr)
	}
	// Use a deliberately limited catalog so this admission regression remains
	// independent of the native adapter gaining additional options.
	registration.Description.SupportedOptions = []string{providercontract.OptionContinuation}
	registration.Description.Interaction = taskinteraction.InteractionCapabilities{}
	registration.Description.DefaultInteractive = false
	catalog, catalogErr := commonprovider.NewCatalog(registration)
	if catalogErr != nil {
		t.Fatal(catalogErr)
	}

	root := filepath.Join(t.TempDir(), "state")
	workspace := filepath.Join(t.TempDir(), "workspace")
	if err := os.Mkdir(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	brief := filepath.Join(t.TempDir(), "brief.md")
	if err := os.WriteFile(brief, []byte("unsupported option"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{
		"dispatch", "--budget", "1m", "--json", "--root", root, "--provider", "antigravity:print", "--brief", brief,
		"--cwd", workspace, "--permission", "workspace-write", "--model", "explicit-model", "--pueue-config", filepath.Join(t.TempDir(), "missing.yml"),
	}, &stdout, &stderr, app.Dependencies{ResourceChecker: resourcecheck.Clear(), Catalog: catalog, InitialSupervisorExecutable: filepath.Join(t.TempDir(), "missing-pueue")})
	if code != 2 {
		t.Fatalf("unsupported option exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.TaskRecord != "not_created" || response.Failure == nil ||
		response.Failure.Code != "unsupported_option" ||
		response.Failure.Stage != "prepare-provider" ||
		response.Failure.NextAction != "correct_request" {
		t.Fatalf("unsupported option was not classified safely: %+v", response)
	}
	entries, err := os.ReadDir(filepath.Join(root, "tasks"))
	if err == nil {
		if len(entries) != 0 {
			t.Fatalf("unsupported option created task authority: %v", entries)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
