package policy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxenv "github.com/hishamkaram/delegation-layer/internal/provider/codex/environment"
	cxprofile "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/profilefixture"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
)

func TestEmptyConfigurationDistinguishesAbsentPresentAndUnsupported(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "config.toml")
	absent, err := emptyConfigSources([]string{path})
	if err != nil || len(absent) != 1 || absent[0].Present || absent[0].SHA256 != "" {
		t.Fatalf("absent: %+v %v", absent, err)
	}
	if err = os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	present, err := emptyConfigSources([]string{path})
	if err != nil || len(present) != 1 || !present[0].Present || present[0].SHA256 != taskdigest.ComputeSHA256(nil) {
		t.Fatalf("present: %+v %v", present, err)
	}
	for _, data := range []string{"[mcp_servers.example]\ncommand='example'", "[features]\nhooks=true", "sandbox_mode='danger-full-access'", "# nonempty config requires separate support"} {
		if err = os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err = emptyConfigSources([]string{path}); !errors.Is(err, cxcontract.ErrUnsupportedProfile) {
			t.Fatalf("accepted unsupported control source: %v", err)
		}
	}
}

func TestPolicyDigestBindsNonSecretSourcesAndPlacement(t *testing.T) {
	request := cxprofile.Request()
	environment := cxenv.Profile{WritableRoots: []string{"/runtime"}}
	sources := []effectivepolicy.PolicySourceDigest{{Path: "/config.toml", Kind: "empty-native-config"}}
	runtimeSHA256 := taskdigest.ComputeSHA256([]byte("test runtime"))
	first, err := SealPolicy(request, environment, sources, runtimeSHA256)
	if err != nil {
		t.Fatal(err)
	}
	sources[0].Present, sources[0].SHA256 = true, taskdigest.ComputeSHA256(nil)
	changed, err := SealPolicy(request, environment, sources, runtimeSHA256)
	if err != nil || changed.Digest == first.Digest {
		t.Fatalf("configuration presence drift escaped digest: %v", err)
	}
	environment.WritableRoots = []string{"/other-runtime"}
	placement, err := SealPolicy(request, environment, sources, runtimeSHA256)
	if err != nil || placement.Digest == changed.Digest {
		t.Fatalf("runtime placement drift escaped digest: %v", err)
	}
	request.CanonicalCwd = "/other-workspace"
	workspace, err := SealPolicy(request, environment, sources, runtimeSHA256)
	if err != nil || workspace.Digest == placement.Digest {
		t.Fatalf("workspace drift escaped digest: %v", err)
	}
}

func TestManagedInspectionFailureStopsPolicyPreparation(t *testing.T) {
	failure := errors.New("injected preference API failure")
	_, err := EffectivePolicy(cxprofile.Request(), cxenv.Profile{}, time.Now(), func() ([]effectivepolicy.PolicySourceDigest, error) { return nil, failure }, taskdigest.ComputeSHA256([]byte("test runtime")))
	if !errors.Is(err, failure) {
		t.Fatalf("managed lookup failure lost: %v", err)
	}
}

// The historical isolated profile proves that file authentication will not
// refresh during the task budget. An unlimited budget has no such window, so
// it is refused before any policy source is read, never given a deadline.
func TestHistoricalPolicyRefusesUnlimitedBudgetBeforeReadingSources(t *testing.T) {
	request := cxprofile.Request()
	request.RequestedConfig.Budget, request.BudgetNanos = "unlimited", 0
	managed := func() ([]effectivepolicy.PolicySourceDigest, error) {
		t.Fatal("unlimited historical preparation read managed policy sources")
		return nil, nil
	}
	_, err := EffectivePolicy(request, cxenv.Profile{}, time.Now(), managed, taskdigest.ComputeSHA256([]byte("test runtime")))
	if !errors.Is(err, cxcontract.ErrUnsupportedProfile) || !strings.Contains(err.Error(), "requires a finite task budget") {
		t.Fatalf("unlimited historical policy error = %v", err)
	}
	request.RequestedConfig.Budget, request.BudgetNanos = "unlimited", 1
	if _, err = EffectivePolicy(request, cxenv.Profile{}, time.Now(), managed, taskdigest.ComputeSHA256([]byte("test runtime"))); !errors.Is(err, cxcontract.ErrUnsupportedProfile) {
		t.Fatalf("inconsistent budget reached historical policy: %v", err)
	}
}
