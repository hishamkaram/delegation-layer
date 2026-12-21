package sealpredicate

import (
	"bytes"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/internal/sealfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestCompleteManifestAndPredicate(t *testing.T) {
	stdout := []byte("  exact raw answer\n")
	seal := sealfixture.New(t, stdout)
	verdict, basename, answer, err := EvaluateFixturePredicate(seal, stdout)
	if err != nil || verdict != task.VerdictCommitted || basename != "result.txt" || !bytes.Equal(answer, stdout) {
		t.Fatalf("exact answer lost: %q %s %s %v", answer, verdict, basename, err)
	}
	if _, _, _, replaceErr := EvaluateFixturePredicate(seal, []byte("replacement")); !errors.Is(replaceErr, task.ErrEvidenceFault) {
		t.Fatalf("unsealed replacement accepted: %v", replaceErr)
	}
	unknown := predicateref.FixturePredicateRef()
	unknown.Version = "2"
	if _, lookupErr := EvaluateRegisteredPredicate(unknown, seal); !errors.Is(lookupErr, task.ErrIncompatiblePredicate) {
		t.Fatalf("unknown registry entry accepted: %v", lookupErr)
	}
	for _, path := range []string{"../outside", "raw/../stdout", "raw/extra", "/raw/stdout"} {
		t.Run(path, func(t *testing.T) {
			invalid := sealfixture.New(t, stdout)
			invalid.RawManifest[1].Path = path
			rehashManifest(t, invalid)
			if validateErr := exitrecord.ValidateProviderExitRecord(invalid); !errors.Is(validateErr, task.ErrEvidenceFault) {
				t.Fatalf("escaping/undeclared evidence accepted: %v", validateErr)
			}
		})
	}
	seal.RawManifest = seal.RawManifest[:1]
	rehashManifest(t, seal)
	if validateErr := exitrecord.ValidateProviderExitRecord(seal); !errors.Is(validateErr, task.ErrEvidenceFault) {
		t.Fatalf("missing stdout accepted: %v", validateErr)
	}
	empty := sealfixture.New(t, nil)
	decision, err := EvaluateRegisteredPredicate(predicateref.FixturePredicateRef(), empty)
	if err != nil || decision.Verdict != task.VerdictRejected || string(decision.PayloadContent) != "empty_answer" {
		t.Fatalf("empty success fabricated: %+v %v", decision, err)
	}
}

func rehashManifest(t *testing.T, seal *exitrecord.ProviderExitRecord) {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(seal.RawManifest)
	if err != nil {
		t.Fatal(err)
	}
	seal.ManifestSHA256 = taskdigest.ComputeSHA256(data)
}
