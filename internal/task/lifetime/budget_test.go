package lifetime

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/testsupport/budgetwire"
)

const (
	lifetimeIntentPrefixJSON = `{"schema_version":1,"root_id":"` + budgetwire.Root + `","task_id":"` + budgetwire.Task +
		`","owner_kind":"task","owner_sha256":"4c1029697ee358715d3a14a2add817c4b01651440de808371f78165ac90dc581",` +
		`"scope_kind":"cgroup-v2","assurance":"exact","scope_plan":"cgroup-plan-v1","boot_id":"boot-token",`
	finiteLifetimeIntentJSON    = lifetimeIntentPrefixJSON + `"deadline":"2026-10-11T12:00:00Z","created_at":"2026-10-11T11:00:00Z"}` + "\n"
	unlimitedLifetimeIntentJSON = lifetimeIntentPrefixJSON + `"deadline":"","unlimited":true,"created_at":"2026-10-11T11:00:00Z"}` + "\n"
)

func TestLifetimeIntentDeadlineRepresentation(t *testing.T) {
	finite := validLifetimeIntent()
	budgetwire.AssertCanonicalBytes(t, finite, finiteLifetimeIntentJSON)

	var unlimited LifetimeIntentRecord
	if err := controlrecord.DecodeStrict([]byte(unlimitedLifetimeIntentJSON), &unlimited); err != nil {
		t.Fatal(err)
	}
	if err := ValidateLifetimeIntentRecord(&unlimited); err != nil {
		t.Fatalf("unlimited task intent rejected: %v", err)
	}
	budgetwire.AssertCanonicalBytes(t, unlimited, unlimitedLifetimeIntentJSON)

	for name, mutate := range map[string]func(*LifetimeIntentRecord){
		"unlimited with deadline":  func(r *LifetimeIntentRecord) { r.Deadline = "2026-10-11T12:00:00Z" },
		"inspection owner":         func(r *LifetimeIntentRecord) { r.OwnerKind = LifetimeOwnerInspection },
		"workspace owner":          func(r *LifetimeIntentRecord) { r.OwnerKind = LifetimeOwnerWorkspace },
		"bounded without deadline": func(r *LifetimeIntentRecord) { r.Unlimited = false },
	} {
		record := unlimited
		mutate(&record)
		if err := ValidateLifetimeIntentRecord(&record); err == nil {
			t.Errorf("%s: invalid lifetime intent accepted", name)
		}
	}
}

func TestLifetimeRegistrationDeadlineRepresentationAndIntentMatch(t *testing.T) {
	unlimitedBytes := strings.Replace(legacyLifetimeRegistrationJSON, `"deadline":"2026-10-11T12:00:00Z"`, `"deadline":"","unlimited":true`, 1) + "}\n"
	var registration LifetimeRegistrationRecord
	if err := controlrecord.DecodeStrict([]byte(unlimitedBytes), &registration); err != nil {
		t.Fatal(err)
	}
	if err := ValidateLifetimeRegistrationRecord(&registration); err != nil {
		t.Fatalf("unlimited task registration rejected: %v", err)
	}
	budgetwire.AssertCanonicalBytes(t, registration, unlimitedBytes)
	for name, mutate := range map[string]func(*LifetimeRegistrationRecord){
		"unlimited with deadline":  func(r *LifetimeRegistrationRecord) { r.Deadline = "2026-10-11T12:00:00Z" },
		"workspace owner":          func(r *LifetimeRegistrationRecord) { r.OwnerKind = LifetimeOwnerWorkspace },
		"bounded without deadline": func(r *LifetimeRegistrationRecord) { r.Unlimited = false },
	} {
		record := registration
		mutate(&record)
		if err := ValidateLifetimeRegistrationRecord(&record); err == nil {
			t.Errorf("%s: invalid lifetime registration accepted", name)
		}
	}

	intent := validLifetimeIntent()
	intent.Deadline, intent.Unlimited = "", true
	if !LifetimeIntentMatchesRegistration(&intent, &registration) {
		t.Fatal("unlimited intent did not match its unlimited registration")
	}
	bounded := registration
	bounded.Unlimited = false
	if LifetimeIntentMatchesRegistration(&intent, &bounded) {
		t.Fatal("intent matched a registration with a different unlimited marker")
	}
	finite := validLifetimeIntent()
	finiteRegistration := validLifetimeRegistration()
	if !LifetimeIntentMatchesRegistration(&finite, &finiteRegistration) || LifetimeIntentMatchesRegistration(&finite, &registration) {
		t.Fatal("finite intent matching changed")
	}
}
