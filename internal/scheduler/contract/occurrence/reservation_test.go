package occurrence

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract/internal/testsupport/contractfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestOnlyNewlyCommittedClaimAuthorizesInvocation(t *testing.T) {
	var zero ClaimResult
	cases := []struct {
		name   string
		result ClaimResult
		grant  bool
	}{
		{name: "zero value", result: zero},
		{name: "unknown", result: ClaimResult{Outcome: ClaimUnknown}},
		{name: "unknown with matching readback", result: ClaimResult{Outcome: ClaimUnknown, TaskID: contractfixture.TaskID}},
		{name: "existing other task", result: ClaimResult{Outcome: ClaimExisting, TaskID: strings.Repeat("1", 32)}},
		{name: "existing matching task", result: ClaimResult{Outcome: ClaimExisting, TaskID: contractfixture.TaskID}},
		{name: "undefined outcome", result: ClaimResult{Outcome: ClaimNewlyCommitted + 1, TaskID: contractfixture.TaskID}},
		{name: "newly committed", result: ClaimResult{Outcome: ClaimNewlyCommitted, TaskID: contractfixture.TaskID}, grant: true},
	}
	for _, testCase := range cases {
		if got := testCase.result.AuthorizesInvocation(); got != testCase.grant {
			t.Errorf("%s: authorizes=%v, want %v", testCase.name, got, testCase.grant)
		}
	}
}

func TestValidateClaimRequiresDueStrictlyAfterExpectedCursor(t *testing.T) {
	valid := Claim{ScheduleID: contractfixture.ScheduleID, ExpectedCursor: contractfixture.At(100), Due: contractfixture.At(100).Add(time.Nanosecond), TaskID: contractfixture.TaskID, ArmedAt: contractfixture.At(101)}
	if err := ValidateClaim(valid); err != nil {
		t.Fatalf("valid claim rejected: %v", err)
	}
	cases := map[string]func(*Claim){
		"due at cursor":     func(c *Claim) { c.Due = c.ExpectedCursor },
		"due before cursor": func(c *Claim) { c.Due = contractfixture.At(99) },
		"invalid task id":   func(c *Claim) { c.TaskID = strings.ToUpper(contractfixture.TaskID) },
		"invalid schedule":  func(c *Claim) { c.ScheduleID = contractfixture.TaskID[:10] },
		"local due":         func(c *Claim) { c.Due = time.Unix(200, 0) },
		"zero armed_at":     func(c *Claim) { c.ArmedAt = time.Time{} },
		"zero cursor":       func(c *Claim) { c.ExpectedCursor = time.Time{} },
	}
	for name, mutate := range cases {
		claim := valid
		mutate(&claim)
		if err := ValidateClaim(claim); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestValidateObservationBindsOutcomeDigestToTerminalPublication(t *testing.T) {
	base := Observation{ObservedAt: contractfixture.At(300), Admission: task.AdmissionAdmitted, Liveness: task.LivenessEnded}
	valid := map[string]func(*Observation){
		"pending without digest": func(o *Observation) { o.Publication = task.PublicationPending },
		"unknown with fault":     func(o *Observation) { o.FaultCode = "provider_unavailable" },
		"committed with digest": func(o *Observation) {
			o.Publication, o.OutcomeSHA256 = task.PublicationCommitted, contractfixture.DigestOf('c')
		},
		"rejected with digest": func(o *Observation) {
			o.Publication, o.OutcomeSHA256 = task.PublicationRejected, contractfixture.DigestOf('d')
		},
	}
	for name, mutate := range valid {
		observation := base
		mutate(&observation)
		if err := ValidateOccurrenceObservation(OccurrenceObservation{TaskID: contractfixture.TaskID, Observation: observation}); err != nil {
			t.Errorf("%s rejected: %v", name, err)
		}
	}
	invalid := map[string]func(*Observation){
		"committed without digest": func(o *Observation) { o.Publication = task.PublicationCommitted },
		"pending with digest": func(o *Observation) {
			o.Publication, o.OutcomeSHA256 = task.PublicationPending, contractfixture.DigestOf('c')
		},
		"malformed digest":          func(o *Observation) { o.Publication, o.OutcomeSHA256 = task.PublicationRejected, "C" },
		"raw error text fault":      func(o *Observation) { o.FaultCode = "dial tcp: connection refused" },
		"oversized fault code":      func(o *Observation) { o.FaultCode = strings.Repeat("a", 65) },
		"unknown admission":         func(o *Observation) { o.Admission = task.AdmissionAdmitted + 1 },
		"unknown liveness":          func(o *Observation) { o.Liveness = task.LivenessEnded + 1 },
		"unknown publication":       func(o *Observation) { o.Publication = task.PublicationRejected + 1 },
		"local observation instant": func(o *Observation) { o.ObservedAt = time.Unix(300, 0) },
	}
	for name, mutate := range invalid {
		observation := base
		mutate(&observation)
		if err := ValidateObservation(observation); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestReleaseReferencesMatchTheirKind(t *testing.T) {
	cases := []struct {
		release Release
		valid   bool
	}{
		{release: Release{ReleasedAt: contractfixture.At(400), Kind: ReleaseNotCreated, Ref: "resource_pressure"}, valid: true},
		{release: Release{ReleasedAt: contractfixture.At(400), Kind: ReleaseClosed, Ref: contractfixture.DigestOf('e')}, valid: true},
		{release: Release{ReleasedAt: contractfixture.At(400), Kind: ReleaseNotCreated, Ref: contractfixture.DigestOf('1')}},
		{release: Release{ReleasedAt: contractfixture.At(400), Kind: ReleaseNotCreated, Ref: ""}},
		{release: Release{ReleasedAt: contractfixture.At(400), Kind: ReleaseNotCreated, Ref: "Provider-Failed"}},
		{release: Release{ReleasedAt: contractfixture.At(400), Kind: ReleaseClosed, Ref: "resource_pressure"}},
		{release: Release{ReleasedAt: contractfixture.At(400), Kind: "cancelled", Ref: contractfixture.DigestOf('e')}},
		{release: Release{Kind: ReleaseClosed, Ref: contractfixture.DigestOf('e')}},
	}
	for _, testCase := range cases {
		err := ValidateOccurrenceRelease(OccurrenceRelease{TaskID: contractfixture.TaskID, Release: testCase.release})
		if (err == nil) != testCase.valid {
			t.Errorf("%+v: err=%v, want valid=%v", testCase.release, err, testCase.valid)
		}
	}
	if err := ValidateOccurrenceRelease(OccurrenceRelease{TaskID: "x", Release: cases[0].release}); err == nil {
		t.Fatal("invalid release task id accepted")
	}
}
