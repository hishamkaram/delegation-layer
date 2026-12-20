package group

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/inspection/group/internal/edgerecord"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/testutil/journaltest"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// olderBinaryGenerationFixture leaves a published edge and a successor
// journal that holds its request and a fresh observation but no chain proof
// memo: what a binary that did not prove edges before writing a successor
// journal left behind.
func olderBinaryGenerationFixture(t *testing.T) (store *taskdir.Store, successor grouprecord.GroupRequestRecord, rootDir, memoPath string) {
	t.Helper()
	store, _, successor, rootDir, successorDir := publishedEdgeFixture(t)
	control, err := store.OpenInspectionGroupGenerationContext(t.Context(), grouprecord.GroupGeneration(successor.Supervisor), true)
	mustGroup(t, err)
	_, err = control.Put(groupRequestRecordName, successor)
	mustGroup(t, err)
	observation, err := grouprecord.GroupObservationForSnapshot(successor, edgerecord.Digest(successor), testGroupSnapshot(successor.Name, "Running", 1))
	mustGroup(t, err)
	_, err = control.Put(groupObservationRecordName, observation)
	mustGroup(t, errors.Join(err, control.Close()))
	return store, successor, rootDir, filepath.Join(successorDir, groupChainProofName)
}

func openAndClose(open func() (*GroupJournal, error)) error {
	group, err := open()
	if err != nil {
		return err
	}
	return group.Close()
}

// A successor journal that holds its request but no chain proof memo is no
// witness that its edge was ever proven. A proving read proves the edge on
// every call and writes nothing. The first acting open proves the edge,
// verifies the request and links the memo; from then on nothing is proven.
func TestRequestWithoutChainMemoIsUpgradedByTheFirstActingOpen(t *testing.T) {
	store, successor, rootDir, memoPath := olderBinaryGenerationFixture(t)
	prove := func() error {
		_, _, err := ProveGroupHead(t.Context(), store)
		return err
	}
	open := func() error {
		return openAndClose(func() (*GroupJournal, error) {
			return OpenGroupWithMigration(t.Context(), store, successor.Supervisor, nil)
		})
	}
	for name, act := range map[string]func() error{"proving read": prove, "acting open": open} {
		barriers, err := journaltest.WithBarriers(t, store, rootDir, act)
		if !errors.Is(err, prooferr.ErrUncertainDurability) || barriers.Count(rootDir) != 1 {
			t.Fatalf("%s behind an unwitnessed edge = %v with %d edge journal barriers, want uncertain durability from the one proof", name, err, barriers.Count(rootDir))
		}
		if _, statErr := os.Stat(memoPath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("%s left a chain proof memo behind a failed proof: %v", name, statErr)
		}
	}
	for range 2 {
		barriers, err := journaltest.WithBarriers(t, store, "", prove)
		if err != nil || barriers.Count(rootDir) != 1 {
			t.Fatalf("proving read = %v with %d edge journal barriers, want the proof repeated on every call", err, barriers.Count(rootDir))
		}
	}
	if _, statErr := os.Stat(memoPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("a proving read wrote the chain proof memo: %v", statErr)
	}

	barriers, err := journaltest.WithBarriers(t, store, "", open)
	if err != nil || barriers.Count(rootDir) != 1 {
		t.Fatalf("first acting open = %v with %d edge journal barriers, want the one proof", err, barriers.Count(rootDir))
	}
	if _, statErr := os.Stat(memoPath); statErr != nil {
		t.Fatalf("first acting open did not link the chain proof memo: %v", statErr)
	}
	witnessed := map[string]func() error{
		"proving read": prove,
		"acting open":  open,
		"historical open": func() error {
			return openAndClose(func() (*GroupJournal, error) {
				return OpenGroupHistorical(t.Context(), store, successor.Supervisor)
			})
		},
	}
	for name, act := range witnessed {
		barriers, err = journaltest.WithBarriers(t, store, "", act)
		if err != nil || barriers.Total() != 0 {
			t.Fatalf("%s behind the memo = %v with %d directory barriers, want none", name, err, barriers.Total())
		}
	}
}

// The shared probe writes nothing, so it cannot upgrade a migrated head that
// has no chain proof memo: it reports not ready and leaves the journal as it
// is. Once the exclusive path has materialized the journal it reports ready.
func TestProbeDefersAMigratedHeadWithoutItsChainMemo(t *testing.T) {
	store, successor, _, _ := olderBinaryGenerationFixture(t)
	snapshot := testGroupSnapshot(successor.Name, "Running", 1)
	ready, err := probeGroupUnchanged(t, store, successor.Supervisor, snapshot)
	if ready || err != nil {
		t.Fatalf("probe of an unwitnessed migrated head = ready %t, %v; want a plain not-ready", ready, err)
	}
	mustGroup(t, openAndClose(func() (*GroupJournal, error) {
		return OpenGroupWithMigration(t.Context(), store, successor.Supervisor, nil)
	}))
	ready, err = probeGroupUnchanged(t, store, successor.Supervisor, snapshot)
	if !ready || err != nil {
		t.Fatalf("probe of the materialized head = ready %t, %v; want ready", ready, err)
	}
}

// The memo grants nothing by itself: one that names another chain or another
// stored request fails closed instead of standing in for the proofs.
func TestMismatchedChainMemoFailsClosed(t *testing.T) {
	for _, field := range []string{"chain", "root request", "stored request"} {
		t.Run(field, func(t *testing.T) {
			store, _, successor, _, successorDir := publishedEdgeFixture(t)
			mustGroup(t, openAndClose(func() (*GroupJournal, error) {
				return OpenGroupWithMigration(t.Context(), store, successor.Supervisor, nil)
			}))
			memoPath := filepath.Join(successorDir, groupChainProofName)
			var memo grouprecord.GroupChainProofRecord
			data, err := os.ReadFile(memoPath)
			mustGroup(t, err)
			mustGroup(t, json.Unmarshal(data, &memo))
			other := taskdigest.ComputeSHA256([]byte("another " + field))
			switch field {
			case "chain":
				memo.ChainSHA256 = other
			case "root request":
				memo.RootRequestSHA256 = other
			case "stored request":
				memo.RequestSHA256 = other
			}
			data, err = controlrecord.MarshalCanonical(memo)
			mustGroup(t, err)
			mustGroup(t, os.WriteFile(memoPath, data, 0o600))

			acts := map[string]func() error{
				"proving read": func() error {
					_, _, proveErr := ProveGroupHead(t.Context(), store)
					return proveErr
				},
				"acting open": func() error {
					return openAndClose(func() (*GroupJournal, error) {
						return OpenGroupWithMigration(t.Context(), store, successor.Supervisor, nil)
					})
				},
				"shared probe": func() error {
					_, probeErr := ProbeGroupContext(t.Context(), store, successor.Supervisor, testGroupSnapshot(successor.Name, "Running", 1))
					return probeErr
				},
			}
			for name, act := range acts {
				if actErr := act(); !errors.Is(actErr, task.ErrEvidenceFault) || errors.Is(actErr, prooferr.ErrUncertainDurability) {
					t.Errorf("%s over a memo naming another %s = %v, want an evidence fault", name, field, actErr)
				}
			}
		})
	}
}

// Every completed edge of a longer chain is proven in the journal that holds
// it before the journal at its end is written.
func TestEveryEdgeOfAChainIsProvenBeforeItsLastJournalIsWritten(t *testing.T) {
	store, _, middle, rootDir, middleDir := publishedEdgeFixture(t)
	last := middle
	last.Supervisor.Endpoint += ".last"
	// Preparing the next edge materializes the middle journal behind its memo.
	publishTestGroupMigration(t, store, middle, last)
	lastDir := filepath.Join(store.Root, "inspection-group-"+grouprecord.GroupGeneration(last.Supervisor))
	open := func() error {
		return openAndClose(func() (*GroupJournal, error) {
			return OpenGroupWithMigration(t.Context(), store, last.Supervisor, nil)
		})
	}
	for _, edgeDir := range []string{rootDir, middleDir} {
		_, err := journaltest.WithBarriers(t, store, edgeDir, open)
		if !errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("open behind an unproven edge in %s = %v, want uncertain durability", filepath.Base(edgeDir), err)
		}
		if _, statErr := os.Stat(lastDir); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("last journal was written behind an unproven edge: %v", statErr)
		}
	}
	barriers, err := journaltest.WithBarriers(t, store, "", open)
	if err != nil || barriers.Count(rootDir) != 1 || barriers.Count(middleDir) != 1 {
		t.Fatalf("first open = %v with %d and %d edge journal barriers, want one proof in each", err, barriers.Count(rootDir), barriers.Count(middleDir))
	}
	barriers, err = journaltest.WithBarriers(t, store, "", open)
	if err != nil || barriers.Total() != 0 {
		t.Fatalf("reopen behind the memo = %v with %d directory barriers, want none", err, barriers.Total())
	}
}

// The memo is linked behind a durable request. A request or memo whose own
// publication fails stops the open with uncertain durability; the retry
// reclassifies the linked winner under the same lease and finishes.
func TestFailedMemoPublicationStopsTheOpenAndRetries(t *testing.T) {
	for _, failing := range []string{groupRequestRecordName, groupChainProofName} {
		t.Run(failing, func(t *testing.T) {
			store, _, successor, _, successorDir := publishedEdgeFixture(t)
			open := func() (*GroupJournal, error) {
				return OpenGroupWithMigration(t.Context(), store, successor.Supervisor, nil)
			}
			previous := store.FaultInjector()
			store.SetFaultInjector(&groupPostLinkFault{target: failing})
			group, err := open()
			store.SetFaultInjector(previous)
			if group != nil || !errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("open with a failed %s publication = %v, %v; want uncertain durability and no journal", failing, group, err)
			}
			if failing == groupRequestRecordName {
				if _, statErr := os.Stat(filepath.Join(successorDir, groupChainProofName)); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("memo was linked behind a request that was not durable: %v", statErr)
				}
			}
			mustGroup(t, openAndClose(open))
			barriers, err := journaltest.WithBarriers(t, store, "", func() error { return openAndClose(open) })
			if err != nil || barriers.Total() != 0 {
				t.Fatalf("reopen after the retry = %v with %d directory barriers, want none", err, barriers.Total())
			}
		})
	}
}

// publishedEdgeFixture leaves a completed root-to-successor edge whose
// successor journal has never been created, as after a migration whose
// publisher stopped right after linking the edge.
func publishedEdgeFixture(t *testing.T) (store *taskdir.Store, root, successor grouprecord.GroupRequestRecord, rootDir, successorDir string) {
	t.Helper()
	store = groupTestStore(t)
	group, err := OpenGroup(store, groupTestBinding())
	mustGroup(t, err)
	root = group.Request()
	mustGroup(t, group.Close())
	successor = root
	successor.Supervisor.Endpoint += ".successor"
	publishTestGroupMigration(t, store, root, successor)
	rootDir = filepath.Join(store.Root, "inspection-group")
	successorDir = filepath.Join(store.Root, "inspection-group-"+grouprecord.GroupGeneration(successor.Supervisor))
	if _, err = os.Stat(successorDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fixture did not leave the successor journal absent: %v", err)
	}
	return store, root, successor, rootDir, successorDir
}

// A reader that creates a successor journal acts on the edge that names it,
// so the edge is proven in its own journal first: a failed barrier is
// uncertain durability, creates nothing, and a retry repeats the proof.
func TestSuccessorJournalIsCreatedOnlyAfterItsEdgeIsProven(t *testing.T) {
	closeGroup := func(group *GroupJournal, err error) error {
		if err != nil {
			return err
		}
		return group.Close()
	}
	cases := map[string]func(*taskdir.Store, grouprecord.GroupRequestRecord) error{
		"current head": func(store *taskdir.Store, successor grouprecord.GroupRequestRecord) error {
			return closeGroup(OpenGroupWithMigration(t.Context(), store, successor.Supervisor, nil))
		},
		"historical generation": func(store *taskdir.Store, successor grouprecord.GroupRequestRecord) error {
			return closeGroup(OpenGroupHistorical(t.Context(), store, successor.Supervisor))
		},
		"next migration source": func(store *taskdir.Store, successor grouprecord.GroupRequestRecord) error {
			next := successor
			next.Supervisor.Endpoint += ".next"
			return PrepareGroupMigration(t.Context(), store, successor, next)
		},
	}
	for name, act := range cases {
		t.Run(name, func(t *testing.T) { requireEdgeProofBeforeSuccessorJournal(t, act) })
	}
}

func requireEdgeProofBeforeSuccessorJournal(t *testing.T, act func(*taskdir.Store, grouprecord.GroupRequestRecord) error) {
	t.Helper()
	store, _, successor, rootDir, successorDir := publishedEdgeFixture(t)

	barriers, err := journaltest.WithBarriers(t, store, rootDir, func() error { return act(store, successor) })
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("acting on an unproven edge = %v, want uncertain durability", err)
	}
	if barriers.Count(rootDir) != 1 {
		t.Fatalf("edge journal barriers = %d, want the one proof", barriers.Count(rootDir))
	}
	if _, statErr := os.Stat(successorDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("successor journal was written from an unproven edge: %v", statErr)
	}

	barriers, err = journaltest.WithBarriers(t, store, "", func() error { return act(store, successor) })
	if err != nil {
		t.Fatalf("retry after the barrier recovered: %v", err)
	}
	if barriers.Count(rootDir) != 1 {
		t.Fatalf("retry edge journal barriers = %d, want the repeated proof", barriers.Count(rootDir))
	}
	if _, statErr := os.Stat(filepath.Join(successorDir, groupRequestRecordName)); statErr != nil {
		t.Fatalf("retry did not create the successor journal: %v", statErr)
	}
}

// A proving head read returns a migrated head only once the edge that leads
// to it is durable; it writes nothing, so every call repeats the proof until
// the head's own journal exists, and from then on it issues none.
func TestProveGroupHeadProvesTheEdgeItFollowed(t *testing.T) {
	store, _, successor, rootDir, successorDir := publishedEdgeFixture(t)
	prove := func() error {
		head, migrated, err := ProveGroupHead(t.Context(), store)
		if err == nil && (!migrated || head != successor) {
			t.Fatalf("proven head = %+v migrated=%t, want the successor", head, migrated)
		}
		return err
	}
	barriers, err := journaltest.WithBarriers(t, store, rootDir, prove)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || barriers.Count(rootDir) != 1 {
		t.Fatalf("proving read over an unproven edge = %v with %d edge journal barriers, want uncertain durability from the one proof", err, barriers.Count(rootDir))
	}
	barriers, err = journaltest.WithBarriers(t, store, "", prove)
	if err != nil || barriers.Count(rootDir) != 1 {
		t.Fatalf("proving read retry = %v with %d edge journal barriers, want the repeated proof", err, barriers.Count(rootDir))
	}
	if _, statErr := os.Stat(successorDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("a proving read created the successor journal: %v", statErr)
	}

	group, err := OpenGroupWithMigration(t.Context(), store, successor.Supervisor, nil)
	mustGroup(t, err)
	mustGroup(t, group.Close())
	barriers, err = journaltest.WithBarriers(t, store, "", prove)
	if err != nil || barriers.Total() != 0 {
		t.Fatalf("proving read of an established head = %v with %d directory proof barriers, want none", err, barriers.Total())
	}
}

// Resolving an established chain is a report: the head readers issue no
// directory proof barrier at all, and a reopen of an existing successor
// journal issues none of the journal that holds the edge. Lock-open syncs are
// outside this assertion.
func TestEstablishedChainResolutionIssuesNoEdgeBarrier(t *testing.T) {
	store, root, successor, rootDir, _ := publishedEdgeFixture(t)
	group, err := OpenGroupWithMigration(t.Context(), store, successor.Supervisor, nil)
	mustGroup(t, err)
	mustGroup(t, group.Close())

	reports := map[string]func() error{
		"head": func() error {
			head, migrated, readErr := ReadGroupHead(t.Context(), store)
			if readErr == nil && (!migrated || head != successor) {
				t.Fatalf("head = %+v migrated=%t, want the successor", head, migrated)
			}
			return readErr
		},
		"head binding": func() error {
			_, _, readErr := GroupHeadMatchesBinding(t.Context(), store, successor.Supervisor)
			return readErr
		},
		"edge complete": func() error {
			complete, readErr := GroupMigrationComplete(t.Context(), store, root, successor)
			if readErr == nil && !complete {
				t.Fatal("completed edge was not reported")
			}
			return readErr
		},
		"proposals": func() error {
			_, readErr := PreparedGroupMigrationSuccessors(t.Context(), store)
			return readErr
		},
	}
	for name, report := range reports {
		barriers, reportErr := journaltest.WithBarriers(t, store, "", report)
		if reportErr != nil || barriers.Total() != 0 {
			t.Fatalf("%s report = %v with %d directory proof barriers, want none", name, reportErr, barriers.Total())
		}
	}

	reopen := map[string]func() (*GroupJournal, error){
		"current head": func() (*GroupJournal, error) {
			return OpenGroupWithMigration(t.Context(), store, successor.Supervisor, nil)
		},
		"historical generation": func() (*GroupJournal, error) {
			return OpenGroupHistorical(t.Context(), store, successor.Supervisor)
		},
	}
	for name, open := range reopen {
		barriers, openErr := journaltest.WithBarriers(t, store, "", func() error {
			reopened, reopenErr := open()
			if reopenErr != nil {
				return reopenErr
			}
			return reopened.Close()
		})
		if openErr != nil || barriers.Count(rootDir) != 0 {
			t.Fatalf("%s reopen = %v with %d edge journal barriers, want none", name, openErr, barriers.Count(rootDir))
		}
		t.Logf("%s reopen issued %d directory barriers in total", name, barriers.Total())
	}
}
