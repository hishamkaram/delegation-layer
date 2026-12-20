package generationphase

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func privateAdmissionRuntimeFacts(runtime supervisorref.SupervisorRef) Facts {
	return Facts{Published: runtime, PublishedFound: true, Identity: migration.ForBinding(runtime), IdentityFound: true, Settled: true}
}

func TestPrivateAdmissionRuntimeRefusalUsesCanonicalReadyPredicate(t *testing.T) {
	runtime := rootfixture.AdmissionBinding("/state")
	for _, row := range []struct {
		name    string
		change  func(*Facts, *supervisorref.SupervisorRef)
		refused bool
	}{
		{"exact", func(*Facts, *supervisorref.SupervisorRef) {}, false},
		{"different client path", func(_ *Facts, r *supervisorref.SupervisorRef) { r.ClientExecutable = "/different/pueue" }, false},
		{"exact alias", func(f *Facts, _ *supervisorref.SupervisorRef) { f.AliasPresent = true }, false},
		{"migration present", func(f *Facts, _ *supervisorref.SupervisorRef) { f.MigrationPresent = true }, false},
		{"daemon path", func(_ *Facts, r *supervisorref.SupervisorRef) { r.DaemonExecutable = "/different/pueued" }, false},
		{"logical identity", func(_ *Facts, r *supervisorref.SupervisorRef) {
			r.ConfigDigest = taskdigest.ComputeSHA256([]byte("different config"))
		}, true},
		{"unsettled", func(f *Facts, r *supervisorref.SupervisorRef) {
			f.Settled = false
			r.DaemonExecutable = "/different/pueued"
		}, false},
		{"missing publication", func(f *Facts, r *supervisorref.SupervisorRef) {
			f.PublishedFound = false
			r.DaemonExecutable = "/different/pueued"
		}, false},
		{"missing identity", func(f *Facts, r *supervisorref.SupervisorRef) {
			f.IdentityFound = false
			r.DaemonExecutable = "/different/pueued"
		}, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			facts, selected := privateAdmissionRuntimeFacts(runtime), runtime
			row.change(&facts, &selected)
			refused, err := facts.RuntimeRefused(selected)
			if err != nil || refused != row.refused {
				t.Fatalf("canonical runtime refusal=%t err=%v, want %t", refused, err, row.refused)
			}
		})
	}
}

func TestPrivateAdmissionRuntimeRequiredFaultsSurviveUnsettledOrMissingFacts(t *testing.T) {
	runtime := rootfixture.AdmissionBinding("/state")
	publication, identity, transition, rawPublication := errors.New("publication read"), errors.New("identity read"), errors.New("bootstrap read"), errors.New("identity publication close")
	for _, missing := range []string{"none", "unsettled", "publication", "identity"} {
		facts := privateAdmissionRuntimeFacts(runtime)
		facts.PublishedErr, facts.IdentityErr, facts.TransitionErr, facts.IdentityPublicationReadErr = publication, identity, transition, rawPublication
		switch missing {
		case "unsettled":
			facts.Settled = false
		case "publication":
			facts.PublishedFound = false
		case "identity":
			facts.IdentityFound = false
		}
		refused, err := facts.RuntimeRefused(runtime)
		if refused || !errors.Is(err, publication) || !errors.Is(err, identity) || !errors.Is(err, transition) || !errors.Is(err, rawPublication) {
			t.Fatalf("required fault graph lost for %s: %v", missing, err)
		}
	}
}

func TestPrivateAdmissionRuntimeLeavesAliasAndMigrationErrorsToExistingOwners(t *testing.T) {
	runtime := rootfixture.AdmissionBinding("/state")
	facts := privateAdmissionRuntimeFacts(runtime)
	facts.AliasErr, facts.AliasPublicationErr, facts.MigrationErr = errors.New("alias read"), errors.New("alias publication read"), errors.New("migration read")
	refused, err := facts.RuntimeRefused(runtime)
	if err != nil || refused {
		t.Fatalf("preflight adopted retirement policy: refused=%t err=%v", refused, err)
	}
}
