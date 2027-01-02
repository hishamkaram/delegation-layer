package startupstatus

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/originfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// startupRecords holds the records of one root in memory. The owner behind them
// writes the rest of its records right after the first evidence read.
type startupRecords struct {
	files   map[string][]byte
	advance func()
}

func (r *startupRecords) put(t *testing.T, name string, record any) {
	t.Helper()
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	r.files[name] = data
}

func (r *startupRecords) read(_ context.Context, name string) ([]byte, error) {
	data, found := r.files[name]
	if !found {
		return nil, os.ErrNotExist
	}
	return data, nil
}

func (r *startupRecords) Names(context.Context) ([]string, error) {
	names := []string{}
	for name := range r.files {
		names = append(names, name)
	}
	slices.Sort(names)
	return names, nil
}

func (*startupRecords) Refuse(verdict error) error { return verdict }

func (r *startupRecords) ReadIntent(ctx context.Context, name string) (infrastartup.StartupIntent, error) {
	return decodeRecord[infrastartup.StartupIntent](ctx, r, name)
}

func (r *startupRecords) ReadAssumption(ctx context.Context, name string) (infrastartup.StartupAssumption, error) {
	defer r.advanceOnce()
	return decodeRecord[infrastartup.StartupAssumption](ctx, r, name)
}

func (r *startupRecords) ReadPublication(ctx context.Context, name string) (infrastartup.OwnerPublication, error) {
	return decodeRecord[infrastartup.OwnerPublication](ctx, r, name)
}

func (r *startupRecords) advanceOnce() {
	if advance := r.advance; advance != nil {
		r.advance = nil
		advance()
	}
}

func decodeRecord[T any](ctx context.Context, r *startupRecords, name string) (record T, _ error) {
	data, err := r.read(ctx, name)
	if err != nil {
		return record, err
	}
	return record, controlrecord.DecodeStrict(data, &record)
}

func statusPin(t *testing.T) taskdir.RootPin {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(originfixture.TestOrigin(t).Root(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return pin
}

func statusIntent(t *testing.T, pin taskdir.RootPin, bootID string) infrastartup.StartupIntent {
	t.Helper()
	intent := startupfixture.StartupIntentFixture(t)
	intent.Inputs.BootID = bootID
	intent.Inputs.Root, intent.Inputs.RootID = pin.Root(), pin.RootID()
	intent.Inputs.RootDevice, intent.Inputs.RootInode = pin.Device(), pin.Inode()
	now := time.Now().UTC()
	intent.AcceptedAt = now.Add(-time.Second).Format(time.RFC3339Nano)
	intent.Deadline = now.Add(time.Hour).Format(time.RFC3339Nano)
	startupfixture.RefreshIntentDigest(t, &intent)
	return intent
}

func currentBoot(t *testing.T) string {
	t.Helper()
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	return boot
}

func statusEvidence(t *testing.T, intent infrastartup.StartupIntent) startupsettlement.Evidence {
	t.Helper()
	self, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	reference := startupfixture.SettlementReference(t, intent)
	assumption := infrastartup.StartupAssumption{
		Startup: reference, UID: os.Geteuid(), AssumedAt: intent.AcceptedAt,
		Process: infrastartup.ProcessIdentity{PID: self.PID(), StartToken: self.StartToken()},
	}
	digest, err := assumption.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}
	return startupsettlement.Evidence{Intent: intent, Assumption: &assumption, Publication: &infrastartup.OwnerPublication{
		Protocol: infraprotocol.RecordProtocolVersion, Startup: reference, AssumptionSHA256: digest,
		Endpoint: infrastartup.EndpointIdentity{
			Path:         infrastartup.OwnerEndpointPath(intent.Inputs.Root, intent.Sequence),
			DirectoryDev: intent.Inputs.RootDevice, DirectoryInode: intent.Inputs.RootInode, SocketInode: 24,
		},
	}}
}

// An owner can start and end between two reads of a command that waits for it.
// That owner is over, not damaged.
func TestRequireJoinableBesideAnOwnerThatStartsAndEnds(t *testing.T) {
	pin, boot := statusPin(t), currentBoot(t)
	intent := statusIntent(t, pin, boot)
	evidence := statusEvidence(t, intent)
	absent := func(processidentity.ProcessRef) (bool, error) { return false, nil }
	settlement, err := evidence.Observe(startupfixture.SettlementReference(t, intent), boot, time.Now().UTC(), absent)
	if err != nil {
		t.Fatal(err)
	}
	records := &startupRecords{files: map[string][]byte{}}
	records.put(t, recordpath.IntentName(1), intent)
	records.advance = func() {
		records.put(t, recordpath.AssumptionName(1), evidence.Assumption)
		records.put(t, recordpath.PublicationName(1), evidence.Publication)
		records.put(t, recordpath.SettlementName(1), settlement)
	}
	if _, err = requireJoinable(t.Context(), records, records.read, pin, intent, boot); err != nil {
		t.Fatalf("a healthy start was reported as damaged evidence: %v", err)
	}
	if _, err = requireJoinable(t.Context(), records, records.read, pin, intent, boot); !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("ended owner is still joinable: %v", err)
	}
}

// After a reboot the newest record stays the old one until the starting command
// writes its own. It is never joined, and damage in it is still reported.
func TestRequireJoinableOfAnEarlierBoot(t *testing.T) {
	pin, boot := statusPin(t), currentBoot(t)
	intent := statusIntent(t, pin, startupfixture.OtherStableBoot(t, boot))
	evidence := statusEvidence(t, intent)
	for _, test := range []struct {
		name string
		add  func(*startupRecords)
		want error
	}{
		{"unassumed", func(*startupRecords) {}, task.ErrLockBusy},
		{"published", func(r *startupRecords) {
			r.put(t, recordpath.AssumptionName(1), evidence.Assumption)
			r.put(t, recordpath.PublicationName(1), evidence.Publication)
		}, task.ErrLockBusy},
		{"publication without assumption", func(r *startupRecords) {
			r.put(t, recordpath.PublicationName(1), evidence.Publication)
		}, task.ErrEvidenceFault},
		{"invalid settlement", func(r *startupRecords) {
			r.put(t, recordpath.SettlementName(1), startupsettlement.Record{Protocol: infraprotocol.RecordProtocolVersion})
		}, task.ErrEvidenceFault},
	} {
		t.Run(test.name, func(t *testing.T) {
			records := &startupRecords{files: map[string][]byte{}}
			records.put(t, recordpath.IntentName(1), intent)
			test.add(records)
			_, err := requireJoinable(t.Context(), records, records.read, pin, intent, boot)
			if !errors.Is(err, test.want) || errors.Is(err, task.ErrLockBusy) != errors.Is(test.want, task.ErrLockBusy) {
				t.Fatalf("earlier boot: %v", err)
			}
		})
	}
}
