package strayfile_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/treefixture"
)

const finderFile = ".DS_Store"

// recordFolder is a folder that holds records, and the operation that refuses
// it when it holds something else.
type recordFolder struct {
	path string
	read func() error
}

func stopFolder(t *testing.T, store *taskdir.Store) recordFolder {
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	path := filepath.Join(td.Dir, "stop")
	testassert.Must(t, os.Mkdir(path, 0o700))
	return recordFolder{path, func() error { _, err := td.ReadStopRecords(); return err }}
}

func originFolder(family string) func(*testing.T, *taskdir.Store) recordFolder {
	return func(t *testing.T, store *taskdir.Store) recordFolder {
		root := connectorfixture.Enable(t, store)
		_, err := store.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", root)
		testassert.Must(t, err)
		_, err = store.FenceTaskNamespaceContext(t.Context(), strings.Repeat("1", 32), nil)
		testassert.Must(t, err)
		path := filepath.Join(store.Root, family)
		if family == "gateway-origins" {
			gateways, readErr := os.ReadDir(path)
			testassert.Must(t, readErr)
			path = filepath.Join(path, gateways[0].Name())
		}
		return recordFolder{path, func() error {
			page, readErr := store.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, root)
			if readErr == nil && (!page.Complete || len(page.Entries) != 1) {
				t.Fatalf("inventory = %+v, want the one refusal", page)
			}
			return readErr
		}}
	}
}

func partialTask(t *testing.T, store *taskdir.Store) string {
	connectorfixture.Enable(t, store)
	request, _, brief := taskfixture.Input(t, store.RootID)
	path := filepath.Join(store.Root, "tasks", request.TaskID)
	testassert.Must(t, os.MkdirAll(path, 0o700))
	testassert.Must(t, os.WriteFile(filepath.Join(path, "brief.md"), brief, 0o600))
	return path
}

func partialFolder(child string) func(*testing.T, *taskdir.Store) recordFolder {
	return func(t *testing.T, store *taskdir.Store) recordFolder {
		path := partialTask(t, store)
		id := filepath.Base(path)
		folder := filepath.Join(path, child)
		testassert.Must(t, os.MkdirAll(folder, 0o700))
		return recordFolder{folder, func() error {
			result, err := store.FencePartialTaskContext(t.Context(), id, taskdir.PartialFenceSelection{OperatorUnattributed: true})
			if err == nil && result.Resolution != "permanently_refused" {
				t.Fatalf("fence = %+v, want a permanent refusal", result)
			}
			return err
		}}
	}
}

// Each reader skips a file that only another program can have written and
// leaves it as it is. It still refuses a name that could be a damaged record,
// and says which one.
func TestRecordFoldersSkipOnlyForeignFiles(t *testing.T) {
	for name, folder := range map[string]func(*testing.T, *taskdir.Store) recordFolder{
		"stop":              stopFolder,
		"task refusals":     originFolder("task-refusals"),
		"gateway admission": originFolder("gateway-origins"),
		"partial task":      partialFolder("."),
		"partial lifetime":  partialFolder("lifetime"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Run("foreign", func(t *testing.T) {
				store := storefixture.Open(t, taskdir.InitStore)
				subject := folder(t, store)
				stray := filepath.Join(subject.path, finderFile)
				testassert.Must(t, os.WriteFile(stray, []byte("stray"), 0o644))
				before, err := os.Lstat(stray)
				testassert.Must(t, err)
				testassert.Must(t, subject.read())
				requireUntouched(t, stray, before)
			})
			for _, damaged := range []string{"unexpected", ".task.json"} {
				t.Run(damaged, func(t *testing.T) {
					store := storefixture.Open(t, taskdir.InitStore)
					subject := folder(t, store)
					testassert.Must(t, os.WriteFile(filepath.Join(subject.path, damaged), nil, 0o600))
					err := subject.read()
					if err == nil || !strings.Contains(err.Error(), `"`+damaged+`"`) || strings.Contains(err.Error(), store.Root) {
						t.Fatalf("damaged name = %v, want a refusal that names it inside the state root", err)
					}
				})
			}
			t.Run("directory", func(t *testing.T) {
				store := storefixture.Open(t, taskdir.InitStore)
				subject := folder(t, store)
				testassert.Must(t, os.Mkdir(filepath.Join(subject.path, finderFile), 0o700))
				if err := subject.read(); err == nil || !strings.Contains(err.Error(), finderFile) {
					t.Fatalf("directory = %v, want a refusal that names it", err)
				}
			})
		})
	}
}

// A gateway is admitted again by a second reader of the same records. It skips
// the same foreign file, and a damaged name still stops it.
func TestGatewayReadmissionSkipsOnlyForeignFiles(t *testing.T) {
	for name, allowed := range map[string]bool{"": true, finderFile: true, "notes.txt": false} {
		t.Run("beside "+name, func(t *testing.T) {
			store := storefixture.Open(t, taskdir.InitStore)
			root := connectorfixture.Enable(t, store)
			_, err := store.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", root)
			testassert.Must(t, err)
			gateways, err := filepath.Glob(filepath.Join(store.Root, "gateway-origins", "*"))
			testassert.Must(t, err)
			if name != "" {
				testassert.Must(t, os.WriteFile(filepath.Join(gateways[0], name), []byte("stray"), 0o644))
			}
			_, err = store.OriginBarrierContext(t.Context(), "gateway", "recovery-2", "generation", "generation-2", root)
			if allowed != (err == nil) || !allowed && entryrefusal.Of(err) == nil {
				t.Fatalf("second admission = %v, want allowed %t", err, allowed)
			}
		})
	}
}

// The two origin folders lie directly in the state root, so their refusal also
// reaches programs as a fact.
func TestOriginFoldersRefuseWithAFact(t *testing.T) {
	for family, kind := range map[string]string{"task-refusals": "task refusal", "gateway-origins": "gateway admission"} {
		t.Run(family, func(t *testing.T) {
			store := storefixture.Open(t, taskdir.InitStore)
			subject := originFolder(family)(t, store)
			testassert.Must(t, os.WriteFile(filepath.Join(subject.path, "notes.txt"), nil, 0o600))
			inside, err := filepath.Rel(store.Root, subject.path)
			testassert.Must(t, err)
			fact := entryrefusal.Of(subject.read())
			if fact == nil || fact.ReasonCode != entryrefusal.Unexpected || fact.Name != inside+"/notes.txt" || !strings.Contains(fact.Message, kind+` entry "notes.txt"`) {
				t.Fatalf("fact = %+v, want %s/notes.txt", fact, inside)
			}
		})
	}
}

// A stray file beside the first record is not evidence of later work.
func TestUnfinishedCreationIgnoresForeignFiles(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	path := partialTask(t, store)
	for name, want := range map[string]bool{finderFile: true, "unexpected": false} {
		planted := filepath.Join(path, name)
		testassert.Must(t, os.WriteFile(planted, nil, 0o600))
		unfinished, err := store.CreationUnfinished(t.Context(), filepath.Base(path))
		testassert.Must(t, err)
		if unfinished != want {
			t.Errorf("creation beside %s unfinished = %t, want %t", name, unfinished, want)
		}
		testassert.Must(t, os.Remove(planted))
	}
}

// Every control folder gets its names from one reader, and the two passive
// journals from their own.
func TestControlFoldersListNoForeignFiles(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	infrastructure, err := store.OpenInfrastructureContext(t.Context(), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, infrastructure.Close()) })
	host, err := store.OpenSchedulerHostContext(t.Context(), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, host.Close()) })
	for _, folder := range []string{"infrastructure", "scheduler-host"} {
		testassert.Must(t, os.WriteFile(filepath.Join(store.Root, folder, finderFile), []byte("stray"), 0o644))
		testassert.Must(t, os.WriteFile(filepath.Join(store.Root, folder, "unexpected"), nil, 0o600))
	}
	before := treefixture.Snapshot(t, store.Root)
	reader := storefixture.ReadOnly(t, store.Root, taskdir.OpenReadOnlyStoreContext)
	locked := func(control *taskdir.ControlDir) func() ([]string, error) {
		return func() (names []string, err error) {
			err = control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
				names, err = tx.RecordNames()
				return err
			})
			return names, err
		}
	}
	for name, list := range map[string]func() ([]string, error){
		"infrastructure transaction": locked(infrastructure),
		"scheduler transaction":      locked(host),
		"infrastructure journal":     func() ([]string, error) { return reader.InfrastructureRecordNamesContext(t.Context()) },
		"scheduler journal":          func() ([]string, error) { return reader.SchedulerHostRecordNamesContext(t.Context()) },
	} {
		names, err := list()
		testassert.Must(t, err)
		if slices.Contains(names, finderFile) || !slices.Contains(names, "unexpected") {
			t.Errorf("%s = %q, want the possible record without the foreign file", name, names)
		}
	}
	if after := treefixture.Snapshot(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("listing changed the store")
	}
}

func requireUntouched(t *testing.T, path string, before os.FileInfo) {
	t.Helper()
	data, err := os.ReadFile(path)
	testassert.Must(t, err)
	after, err := os.Lstat(path)
	testassert.Must(t, err)
	if string(data) != "stray" || !os.SameFile(before, after) || after.Mode() != before.Mode() || !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("stray file is now %q, %v %v; want %v %v", data, after.Mode(), after.ModTime(), before.Mode(), before.ModTime())
	}
}
