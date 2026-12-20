package guiupgrade_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	sourceconflict "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/sourceconflict"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/profilefixture"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/upgradefixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestGUIUpgradeNoStartConflictUsesEvaluatedSourceFirst(t *testing.T) {
	previous := guiupgrade.Request{Executable: "/original", SavedSource: guiupgrade.Source{Executable: "/saved"}, NoNewNativeOperation: true}
	requested := previous
	requested.Executable, requested.SavedSource.Executable = "/different", "/different-saved"
	err := requested.RetainNoStartIntent(previous)
	detail := sourceconflict.ConflictDetail(err)
	if detail == nil || detail.Stage != "no_start_intent" || detail.Cause != "saved_source_changed" {
		t.Fatalf("wrong evaluated coordinate: %+v %v", detail, err)
	}
}

func TestGUIUpgradeMaintenancePendingRejectsForgedAuthority(t *testing.T) {
	for _, kind := range []string{"valid", "wrong exit", "wrong failure", "transport operation", "public handoff", "verified root", "verified capabilities", "retained A", "no-new authority"} {
		t.Run(kind, func(t *testing.T) { testGUIForgedMaintenancePending(t, kind) })
	}
}

func testGUIForgedMaintenancePending(t *testing.T, kind string) {
	t.Helper()
	request := installedRequest(t)
	request.Version, request.Invocation = 1, strings.Repeat("c", 32)
	request.RuntimePATH, request.PATHSource = profilefixture.RuntimePath, "existing_definition"
	result, err := upgradefixture.MaintenancePending(request)
	if err != nil {
		t.Fatal(err)
	}
	value, err := result.PublicUpgrade()
	if err != nil {
		t.Fatal(err)
	}
	forgeGUIMaintenancePending(kind, &request, &result, &value)
	result.Response, err = json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	err = result.Validate(request)
	if kind == "valid" {
		if err != nil {
			t.Fatal(err)
		}
	} else if !errors.Is(err, guiupgrade.ErrRecord) {
		t.Fatalf("forged pending phase gained retry authority: kind=%s err=%v", kind, err)
	}
}

func forgeGUIMaintenancePending(kind string, request *guiupgrade.Request, result *guiupgrade.Result, value *guiupgrade.PublicResult) {
	switch kind {
	case "wrong exit":
		result.ExitCode = 1
	case "wrong failure":
		value.Failure = "gateway_upgrade_uncertain"
	case "transport operation":
		result.OperationID = "upgrade-v1:" + strings.Repeat("a", 32)
	case "public handoff":
		value.Upgrade.Supervisor.HandoffNeeded = true
	case "verified root":
		value.Upgrade.Native.RootContextMatches = true
	case "verified capabilities":
		value.Upgrade.Native.CapabilitiesVerified = true
	case "retained A":
		request.ExpectedOperation = "upgrade-v1:" + strings.Repeat("a", 32)
	case "no-new authority":
		request.NoNewNativeOperation = true
	}
}

func TestGUIUpgradeMaintenancePendingPreservesExactRetryPins(t *testing.T) {
	previous := installedRequest(t)
	previous.Version, previous.Invocation = 1, strings.Repeat("c", 32)
	previous.RuntimePATH, previous.PATHSource = profilefixture.RuntimePath, "existing_definition"
	previous.SavedSource.Executable = "/historical/prior/delegate"
	result, err := upgradefixture.MaintenancePending(previous)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{"target", "post-CAS source", "source root", "source context"} {
		next := previous
		switch change {
		case "target":
			next.Executable += "-other"
		case "post-CAS source":
			next.SavedSource.Executable = previous.Executable
		case "source root":
			next.SavedSource.Root += "-other"
		case "source context":
			next.SavedSource.Context += "-other"
		}
		if err := next.RetainRetryIntent(previous, result); !errors.Is(err, task.ErrRequestConflict) {
			t.Fatalf("pending normal retry relaxed %s: %v", change, err)
		}
	}
}

func TestGUIUpgradeRetainedAuthorityCannotAdoptConflictingObservation(t *testing.T) {
	base := installedRequest(t)
	base.Version, base.Invocation, base.RuntimePATH, base.PATHSource, base.Deadline = 1, strings.Repeat("c", 32), profilefixture.RuntimePath, "existing_definition", time.Now().Add(time.Minute)
	a, b := "upgrade-v1:"+strings.Repeat("a", 32), "upgrade-v1:"+strings.Repeat("b", 32)
	for _, reduced := range []bool{false, true} {
		t.Run(fmt.Sprint(reduced), func(t *testing.T) {
			previous := base
			if reduced {
				previous.NoNewNativeOperation = true
			} else {
				previous.ExpectedOperation = a
			}
			observation := upgradefixture.Reply(previous, 3, b, "draining", true)
			if err := observation.Validate(previous); !errors.Is(err, guiupgrade.ErrRecord) {
				t.Fatalf("conflicting result/request accepted: %v", err)
			}
			next := base
			if err := next.RetainIntent(previous, observation); !errors.Is(err, guiupgrade.ErrRecord) {
				t.Fatalf("conflicting observation gained authority: %v", err)
			}
		})
	}
	previous := base
	previous.NoNewNativeOperation = true
	knownFailure := upgradefixture.Reply(previous, 1, "", "", false)
	next := base
	if err := next.RetainIntent(previous, knownFailure); err != nil || !next.NoNewNativeOperation || next.ExpectedOperation != "" {
		t.Fatalf("known fault dropped retained reduction: %+v %v", next, err)
	}
}
