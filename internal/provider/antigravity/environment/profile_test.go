package environment

import (
	"errors"
	"slices"
	"strings"
	"testing"

	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	agyfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/testsupport"
)

func TestEnvironmentDropsSupervisorBookkeepingAndSortsValues(t *testing.T) {
	home, _ := agyfixture.Profile(t)
	environment, err := Prepare([]string{
		"SHLVL=2", "PUEUE_GROUP=default", "HOME=" + home,
		"GEMINI_API_KEY=fixture-secret", "OLDPWD=" + home, "_=delegate",
		"PUEUE_WORKER_ID=0", "PATH=/usr/bin",
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"SHLVL", "PUEUE_GROUP", "PUEUE_WORKER_ID", "OLDPWD", "_"} {
		for _, entry := range environment.Values {
			if strings.HasPrefix(entry, key+"=") {
				t.Fatalf("volatile supervisor value %q was retained", entry)
			}
		}
	}
	if !slices.IsSorted(environment.Values) {
		t.Fatalf("environment values are not deterministic: %q", environment.Values)
	}
	if slices.Contains(environment.Values, "GEMINI_API_KEY=fixture-secret") {
		t.Fatal("ambient credential entered the queued task environment")
	}
}

func TestEnvironmentRejectsDiscoveryOverridesAndMalformedRoots(t *testing.T) {
	home, _ := agyfixture.Profile(t)
	for _, extra := range []string{"AGY_HOME=/other", "XDG_CONFIG_HOME=/other", "TMPDIR=relative", "GOCACHE=relative", "GOCACHE=OFF", "GOCACHE=off/", "HOME=/duplicate", "invalid"} {
		if _, err := Prepare([]string{"HOME=" + home, extra}, false); !errors.Is(err, agycontract.ErrUnsupportedProfile) {
			t.Errorf("unsupported environment %q accepted: %v", extra, err)
		}
	}
}

func TestEnvironmentAcceptsDisabledGoCacheSentinel(t *testing.T) {
	home, _ := agyfixture.Profile(t)
	environment, err := Prepare([]string{"HOME=" + home, "GOCACHE=off"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(environment.WritableRoots, "off") {
		t.Fatal("GOCACHE=off was recorded as a writable root")
	}
}
