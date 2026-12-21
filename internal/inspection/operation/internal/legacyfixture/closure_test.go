package legacyfixture

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

// privateLifetimeReader decodes copied records only; the domain resolver below
// validates their identity/digest links. This adapter proves no live exclusion.
type privateLifetimeReader struct{ dir string }

func readPrivateLifetime[T any](ctx context.Context, dir, name string) (*T, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	var record T
	if err = controlrecord.DecodeStrict(data, &record); err != nil {
		return nil, err
	}
	return &record, nil
}

func (r privateLifetimeReader) ReadLifetimeIntentContext(ctx context.Context) (*lifetimerecord.LifetimeIntentRecord, error) {
	return readPrivateLifetime[lifetimerecord.LifetimeIntentRecord](ctx, r.dir, "intent.json")
}

func (r privateLifetimeReader) ReadLifetimeRegistrationContext(ctx context.Context) (*lifetimerecord.LifetimeRegistrationRecord, error) {
	return readPrivateLifetime[lifetimerecord.LifetimeRegistrationRecord](ctx, r.dir, "registration.json")
}

func (r privateLifetimeReader) ReadLifetimeWorkerContext(ctx context.Context) (*lifetimerecord.LifetimeWorkerRecord, error) {
	return readPrivateLifetime[lifetimerecord.LifetimeWorkerRecord](ctx, r.dir, "worker.json")
}

func (r privateLifetimeReader) ReadLifetimeWorkerWaitContext(ctx context.Context) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	return readPrivateLifetime[lifetimerecord.LifetimeWorkerWaitRecord](ctx, r.dir, "worker-wait.json")
}

func (r privateLifetimeReader) ReadLifetimeTerminationContext(ctx context.Context) (*lifetimerecord.LifetimeTerminationRecord, error) {
	return readPrivateLifetime[lifetimerecord.LifetimeTerminationRecord](ctx, r.dir, "terminated.json")
}

func (r privateLifetimeReader) ReadLifetimeLaunchesContext(ctx context.Context) ([]lifetimerecord.LifetimeLaunchRecord, error) {
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".launch.json") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	records := make([]lifetimerecord.LifetimeLaunchRecord, 0, len(names))
	for _, name := range names {
		record, err := readPrivateLifetime[lifetimerecord.LifetimeLaunchRecord](ctx, r.dir, name)
		if err != nil {
			return nil, err
		}
		records = append(records, *record)
	}
	return records, nil
}

func TestPrivateStartedTaskClosureBindings(t *testing.T) {
	source := os.Getenv("DELEGATE_PRIVATE_LIFETIME_FIXTURES")
	if source == "" {
		t.Skip("private lifecycle copies not supplied")
	}
	cases := map[string]lifetimeclosure.LifetimeClosureKind{
		"265a78031cd17e11159fc56676b76519": lifetimeclosure.LifetimeClosureRegisteredNative,
		"a9047232968d70aa15ecf79a790caad9": lifetimeclosure.LifetimeClosureRegisteredRecovered,
	}
	for id, want := range cases {
		t.Run(id, func(t *testing.T) {
			evidence, err := lifetimeread.LoadEvidence(t.Context(), privateLifetimeReader{dir: filepath.Join(source, id, "lifetime")})
			if err != nil {
				t.Fatal(err)
			}
			closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
			if err != nil {
				t.Fatal(err)
			}
			if closure.Kind != want {
				t.Fatalf("validated closure kind=%s, expected %s", closure.Kind, want)
			}
		})
	}
}
