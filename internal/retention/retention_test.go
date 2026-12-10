package retention

import (
	"testing"
	"time"
)

var (
	testCutoff = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	oldClosure = testCutoff.Add(-time.Hour)
)

// eligibleFacts is one accepted published task: every fact positively proven.
func eligibleFacts() Facts {
	return Facts{
		Closure:          ClosureExecuted,
		ClosedAt:         oldClosure,
		Publication:      PublicationCommitted,
		Session:          SessionNone,
		NamespaceRefusal: ObservationAbsent,
		GatewayOrigin:    ObservationAbsent,
		RemoteDependency: ObservationAbsent,
		WorkspaceBinding: ObservationAbsent,
		External: ExternalFacts{
			QueueRow:              ObservationAbsent,
			CustodyReleasePending: ObservationAbsent,
			Schedule:              ScheduleNone,
			WorkspaceRegistration: ObservationAbsent,
		},
	}
}

func TestDecideAcceptsEveryEligibleClass(t *testing.T) {
	cases := map[string]func(*Facts){
		"committed":               func(*Facts) {},
		"rejected":                func(f *Facts) { f.Publication = PublicationRejected },
		"closed unsealed":         func(f *Facts) { f.Publication = PublicationClosedUnsealed },
		"never started":           func(f *Facts) { f.Closure, f.Publication = ClosureNeverStarted, PublicationNeverStarted },
		"released successor":      func(f *Facts) { f.Session = SessionReleased },
		"released final schedule": func(f *Facts) { f.External.Schedule = ScheduleReleasedFinal },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			facts := eligibleFacts()
			change(&facts)
			if got := Decide(facts, testCutoff); got != Eligible() {
				t.Fatalf("Decide = %+v, want eligible", got)
			}
		})
	}
}

func TestDecideRefusesEachExclusionWithItsReason(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Facts)
		want   Reason
	}{
		{"closure unproven", func(f *Facts) { f.Closure = ClosureUnproven }, ReasonClosureUnproven},
		{"owner busy", func(f *Facts) { f.Closure = ClosureOwnerBusy }, ReasonOwnerBusy},
		{"namespace refused", func(f *Facts) { f.NamespaceRefusal = ObservationPresent }, ReasonNamespaceRefused},
		{"refused namespace without provable closure", func(f *Facts) {
			f.NamespaceRefusal, f.Closure, f.Publication = ObservationPresent, ClosureUnproven, PublicationUnknown
		}, ReasonNamespaceRefused},
		{"sealed unpublished", func(f *Facts) { f.Publication = PublicationSealedUnpublished }, ReasonCollectRequired},
		{"invalid publication", func(f *Facts) { f.Publication = PublicationInvalid }, ReasonPublicationInvalid},
		{"never-started publication after execution", func(f *Facts) { f.Publication = PublicationNeverStarted }, ReasonPublicationInvalid},
		{"published never-started closure", func(f *Facts) { f.Closure = ClosureNeverStarted }, ReasonPublicationInvalid},
		{"closed at cutoff", func(f *Facts) { f.ClosedAt = testCutoff }, ReasonTooRecent},
		{"closed after cutoff", func(f *Facts) { f.ClosedAt = testCutoff.Add(time.Nanosecond) }, ReasonTooRecent},
		{"gateway origin", func(f *Facts) { f.GatewayOrigin = ObservationPresent }, ReasonGatewayOrigin},
		{"remote dependency", func(f *Facts) { f.RemoteDependency = ObservationPresent }, ReasonRemoteDependency},
		{"workspace binding", func(f *Facts) { f.WorkspaceBinding = ObservationPresent }, ReasonWorkspaceBound},
		{"workspace registration", func(f *Facts) { f.External.WorkspaceRegistration = ObservationPresent }, ReasonWorkspaceBound},
		{"session release pending", func(f *Facts) { f.Session = SessionReleasePending }, ReasonSessionReleasePending},
		{"session release mismatch", func(f *Facts) { f.Session = SessionReleaseMismatch }, ReasonSessionReleaseMismatch},
		{"queue row present", func(f *Facts) { f.External.QueueRow = ObservationPresent }, ReasonQueueRowPresent},
		{"custody pending", func(f *Facts) { f.External.CustodyReleasePending = ObservationPresent }, ReasonCustodyPending},
		{"schedule unresolved", func(f *Facts) { f.External.Schedule = ScheduleUnresolved }, ReasonScheduleUnresolved},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			facts := eligibleFacts()
			tc.change(&facts)
			if got := Decide(facts, testCutoff); got != Refused(tc.want) {
				t.Fatalf("Decide = %+v, want refusal %s", got, tc.want)
			}
		})
	}
}

// Every fact defaults to unknown; any single unknown fact refuses even when
// all others are proven.
func TestDecideRefusesEveryUnknownFact(t *testing.T) {
	cases := map[string]func(*Facts){
		"closure":                func(f *Facts) { f.Closure = ClosureUnknown },
		"closed at":              func(f *Facts) { f.ClosedAt = time.Time{} },
		"publication":            func(f *Facts) { f.Publication = PublicationUnknown },
		"session":                func(f *Facts) { f.Session = SessionUnknown },
		"namespace refusal":      func(f *Facts) { f.NamespaceRefusal = ObservationUnknown },
		"gateway origin":         func(f *Facts) { f.GatewayOrigin = ObservationUnknown },
		"remote dependency":      func(f *Facts) { f.RemoteDependency = ObservationUnknown },
		"workspace binding":      func(f *Facts) { f.WorkspaceBinding = ObservationUnknown },
		"queue row":              func(f *Facts) { f.External.QueueRow = ObservationUnknown },
		"custody":                func(f *Facts) { f.External.CustodyReleasePending = ObservationUnknown },
		"schedule":               func(f *Facts) { f.External.Schedule = ScheduleUnknown },
		"workspace registration": func(f *Facts) { f.External.WorkspaceRegistration = ObservationUnknown },
		"out of range enum":      func(f *Facts) { f.External.QueueRow = Observation(99) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			facts := eligibleFacts()
			change(&facts)
			if got := Decide(facts, testCutoff); got != Refused(ReasonFactsIncomplete) {
				t.Fatalf("Decide = %+v, want %s", got, ReasonFactsIncomplete)
			}
		})
	}
	if got := Decide(Facts{}, testCutoff); got != Refused(ReasonFactsIncomplete) {
		t.Fatalf("zero facts = %+v, want %s", got, ReasonFactsIncomplete)
	}
	if got := Decide(eligibleFacts(), time.Time{}); got != Refused(ReasonFactsIncomplete) {
		t.Fatalf("zero cutoff = %+v, want %s", got, ReasonFactsIncomplete)
	}
}

// Closure is decided before publication: an active task never reports a
// publication or age reason that would suggest a different next action.
func TestDecideReportsClosureBeforeLaterExclusions(t *testing.T) {
	facts := eligibleFacts()
	facts.Closure = ClosureOwnerBusy
	facts.Publication = PublicationSealedUnpublished
	facts.ClosedAt = testCutoff.Add(time.Hour)
	facts.External.QueueRow = ObservationPresent
	if got := Decide(facts, testCutoff); got != Refused(ReasonOwnerBusy) {
		t.Fatalf("Decide = %+v, want %s", got, ReasonOwnerBusy)
	}
}
