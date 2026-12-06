package taskdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"golang.org/x/sys/unix"
)

// The closure memo is a derived acceleration record, never authority. Its
// owner is this package: it is written only after the canonical closure proof
// succeeded under the task exclusions, and read only under those exclusions.
// It binds the exact bytes the canonical proof validated, so an unchanged
// binding reproduces the same proof without re-running the validators. Any
// mismatch falls back to the canonical proof; the memo never grants closure
// on its own and never overrides canonical evidence.
//
// closureMemoSchemaVersion must change whenever canonical closure validation
// changes what it accepts. The version is part of the file name, so each
// version reads and writes only its own memo: another version's memo is
// ignored rather than treated as invalid, and upgrades or downgrades never
// fail closed on a memo they did not write.
const (
	closureMemoSchemaVersion = 1
	closureMemoName          = "closure-verified.v1.json"
	closureMemoNamePrefix    = "closure-verified.v"
	closureMemoNameSuffix    = ".json"
)

// isClosureMemoName reports whether name is the memo of any schema version.
func isClosureMemoName(name string) bool {
	version, found := strings.CutPrefix(name, closureMemoNamePrefix)
	if !found {
		return false
	}
	version, found = strings.CutSuffix(version, closureMemoNameSuffix)
	if !found || version == "" {
		return false
	}
	for _, digit := range version {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

// closureMemoPreparedRecords are the task-directory records the canonical
// prepared-set validation reads. Optional guards bind their absence too.
var closureMemoPreparedRecords = []struct {
	name     string
	limit    int64
	optional bool
}{
	{"brief.md", task.MaxBriefSize, false},
	{"task.json", task.MaxControlRecordSize, false},
	{"meta.json", task.MaxControlRecordSize, false},
	{"submit.json", task.MaxControlRecordSize, true},
	{"provider.start", task.MaxControlRecordSize, true},
}

// closureMemoLifetimeRecords are the fixed lifetime evidence names. Launch
// records are bound by exact inventory in addition to these.
var closureMemoLifetimeRecords = []string{
	lifetimeIntentName,
	lifetimeRegistrationName,
	lifetimeWorkerName,
	lifetimeWorkerWaitName,
	lifetimeTerminationName,
}

type closureMemo struct {
	SchemaVersion   int                  `json:"schema_version"`
	RootID          string               `json:"root_id"`
	TaskID          string               `json:"task_id"`
	Kind            ConnectorClosureKind `json:"kind"`
	Reference       string               `json:"reference"`
	ReferenceSHA256 string               `json:"reference_sha256"`
	Records         []closureMemoRecord  `json:"records"`
	Absent          []string             `json:"absent"`
}

type closureMemoRecord struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

// closureMemoEligible admits only monotonic lifetime closures. A never-started
// proof depends on the continued absence of execution evidence and is excluded.
func closureMemoEligible(kind ConnectorClosureKind) bool {
	switch kind {
	case ConnectorClosureRegisteredNative, ConnectorClosureRegisteredRecovered,
		ConnectorClosureLegacyPreviousBoot, ConnectorClosureUnregisteredRecovered:
		return true
	case ConnectorClosureNeverStarted:
		return false
	}
	return false
}

func (td *TaskDir) closureMemoPath() string {
	return filepath.Join(td.Dir, lifetimeDirectory, closureMemoName)
}

// validate checks the memo's own shape and identity before any comparison.
func (m *closureMemo) validate(rootID, taskID string) error {
	if m.SchemaVersion != closureMemoSchemaVersion || m.RootID != rootID || m.TaskID != taskID || !closureMemoEligible(m.Kind) {
		return fmt.Errorf("%w: closure memo identity mismatch", task.ErrEvidenceFault)
	}
	if err := task.ValidateSHA256(m.ReferenceSHA256); err != nil {
		return fmt.Errorf("%w: closure memo reference digest: %w", task.ErrEvidenceFault, err)
	}
	if len(m.Records) == 0 || uint64(len(m.Records)) > task.MaxLifetimeLaunches+uint64(len(closureMemoPreparedRecords)+len(closureMemoLifetimeRecords)) {
		return fmt.Errorf("%w: closure memo record count", task.ErrEvidenceFault)
	}
	if err := m.validateRecords(); err != nil {
		return err
	}
	if err := m.validateAbsences(); err != nil {
		return err
	}
	return m.validateCoverage()
}

// validateRecords requires strictly sorted, bindable, well-formed records
// that include the reference with its bound digest.
func (m *closureMemo) validateRecords() error {
	referenced := false
	for index, record := range m.Records {
		if index > 0 && m.Records[index-1].Name >= record.Name {
			return fmt.Errorf("%w: closure memo records are not strictly sorted", task.ErrEvidenceFault)
		}
		if !closureMemoBindable(record.Name) {
			return fmt.Errorf("%w: closure memo binds unexpected record", task.ErrEvidenceFault)
		}
		if err := task.ValidateSHA256(record.SHA256); err != nil {
			return fmt.Errorf("%w: closure memo record digest: %w", task.ErrEvidenceFault, err)
		}
		if record.Name == m.Reference {
			referenced = record.SHA256 == m.ReferenceSHA256
		}
	}
	if !referenced {
		return fmt.Errorf("%w: closure memo reference is not bound", task.ErrEvidenceFault)
	}
	return nil
}

// validateAbsences requires strictly sorted, bindable absences that are
// disjoint from the present records.
func (m *closureMemo) validateAbsences() error {
	for index, name := range m.Absent {
		if index > 0 && m.Absent[index-1] >= name {
			return fmt.Errorf("%w: closure memo absences are not strictly sorted", task.ErrEvidenceFault)
		}
		if !closureMemoBindable(name) {
			return fmt.Errorf("%w: closure memo absence is unexpected", task.ErrEvidenceFault)
		}
		if m.binds(name) {
			return fmt.Errorf("%w: closure memo binds a record as both present and absent", task.ErrEvidenceFault)
		}
	}
	return nil
}

// binds reports whether name is a present record. Records are sorted.
func (m *closureMemo) binds(name string) bool {
	_, found := slices.BinarySearchFunc(m.Records, name, func(record closureMemoRecord, target string) int {
		return strings.Compare(record.Name, target)
	})
	return found
}

// validateCoverage requires every fixed record the canonical proof reads to
// be bound as present or absent, and every mandatory prepared record to be
// present, so an incomplete memo can never skip a record the proof checks.
func (m *closureMemo) validateCoverage() error {
	for _, record := range closureMemoPreparedRecords {
		if !m.binds(record.name) && (!record.optional || !slices.Contains(m.Absent, record.name)) {
			return fmt.Errorf("%w: closure memo does not bind %s", task.ErrEvidenceFault, record.name)
		}
	}
	for _, name := range closureMemoLifetimeRecords {
		name = filepath.Join(lifetimeDirectory, name)
		if !m.binds(name) && !slices.Contains(m.Absent, name) {
			return fmt.Errorf("%w: closure memo does not bind %s", task.ErrEvidenceFault, name)
		}
	}
	return nil
}

// closureMemoBindable admits only names the canonical proof reads.
func closureMemoBindable(name string) bool {
	for _, record := range closureMemoPreparedRecords {
		if name == record.name {
			return true
		}
	}
	directory, base := filepath.Split(name)
	if directory != lifetimeDirectory+string(filepath.Separator) {
		return false
	}
	if slices.Contains(closureMemoLifetimeRecords, base) {
		return true
	}
	_, launch, err := taskLifetimeLaunchNaming().parse(base)
	return launch && err == nil
}

// closureMemoDirectories holds the two directories the memo binds, opened once
// so every leaf is a single openat from a validated private directory.
type closureMemoDirectories struct {
	task     *os.File
	lifetime *os.File
}

func (td *TaskDir) openClosureMemoDirectories() (closureMemoDirectories, error) {
	taskDir, err := td.store.openDir(td.Dir)
	if err != nil {
		return closureMemoDirectories{}, err
	}
	lifetimeDir, err := openDirAt(taskDir, lifetimeDirectory, filepath.Join(td.Dir, lifetimeDirectory))
	if errors.Is(err, os.ErrNotExist) {
		// A task that never started has no lifetime directory and no memo.
		return closureMemoDirectories{task: taskDir}, nil
	}
	if err != nil {
		closeFileQuietly(taskDir)
		return closureMemoDirectories{}, err
	}
	return closureMemoDirectories{task: taskDir, lifetime: lifetimeDir}, nil
}

func (d closureMemoDirectories) close() error {
	err := d.task.Close()
	if d.lifetime != nil {
		err = errors.Join(err, d.lifetime.Close())
	}
	return err
}

// openDirAt opens one private child directory of a pinned directory without
// following a symlink.
func openDirAt(parent *os.File, name, path string) (*os.File, error) {
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	directory := os.NewFile(uintptr(fd), path)
	if err = validatePrivateFile(directory, true); err != nil {
		closeFileQuietly(directory)
		return nil, err
	}
	return directory, nil
}

// leaf resolves a bound name to its pinned parent and base name.
func (d closureMemoDirectories) leaf(name string) (*os.File, string) {
	directory, base := filepath.Split(name)
	if directory == "" {
		return d.task, base
	}
	return d.lifetime, base
}

// digest hashes one bound private record through its pinned parent. A missing
// record is returned as os.ErrNotExist for the caller to classify.
func (d closureMemoDirectories) digest(name string) (string, error) {
	parent, base := d.leaf(name)
	file, err := openLeafAt(parent, base, filepath.Join(parent.Name(), base), unix.O_RDONLY)
	if err != nil {
		return "", err
	}
	if err = validatePrivateFile(file, false); err != nil {
		closeFileQuietly(file)
		return "", err
	}
	digest, _, readErr := digestOpenFile(file, closureMemoLimit(name))
	return digest, errors.Join(readErr, file.Close())
}

func closureMemoLimit(name string) int64 {
	for _, record := range closureMemoPreparedRecords {
		if name == record.name {
			return record.limit
		}
	}
	return task.MaxControlRecordSize
}

// lifetimeInventory lists the proof-relevant lifetime names. The owner lock,
// memos of any version and recognized staging files are not evidence; any other
// unexpected entry is reported so the caller can defer to the canonical proof.
func (d closureMemoDirectories) lifetimeInventory(ctx context.Context) (names []string, unexpected bool, err error) {
	// A fresh descriptor gives each enumeration its own directory offset.
	directory, err := openDirAt(d.task, lifetimeDirectory, d.lifetime.Name())
	if err != nil {
		return nil, false, err
	}
	err = scanDirectoryNames(func() error { return ctx.Err() }, directory, func(name string) error {
		switch {
		case name == lifetimeOwnerLockName, isClosureMemoName(name), isStageFile(name):
		case closureMemoBindable(filepath.Join(lifetimeDirectory, name)):
			names = append(names, filepath.Join(lifetimeDirectory, name))
		default:
			unexpected = true
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	slices.Sort(names)
	return names, unexpected, nil
}

// readClosureMemo returns the decoded memo, or nil when none is recorded.
func (td *TaskDir) readClosureMemo(directories closureMemoDirectories) (*closureMemo, error) {
	if directories.lifetime == nil {
		return nil, nil
	}
	file, err := openLeafAt(directories.lifetime, closureMemoName, td.closureMemoPath(), unix.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = validatePrivateFile(file, false); err != nil {
		closeFileQuietly(file)
		return nil, err
	}
	data, readErr := task.ReadControlRecord(file)
	if err = errors.Join(readErr, file.Close()); err != nil {
		return nil, err
	}
	var memo closureMemo
	if err = task.DecodeStrict(data, &memo); err != nil {
		return nil, fmt.Errorf("%w: closure memo: %w", task.ErrEvidenceFault, err)
	}
	if err = memo.validate(td.store.RootID, td.TaskID); err != nil {
		return nil, err
	}
	return &memo, nil
}

// closureMemoMatches reports whether every bound record still has its bound
// digest, every bound absence is still absent and the lifetime inventory is
// exactly the bound one. A mismatch is not a fault: valid evidence may have
// been added after the memo, so the caller runs the canonical proof instead.
func (td *TaskDir) closureMemoMatches(ctx context.Context, directories closureMemoDirectories, memo *closureMemo) (bool, error) {
	inventory, unexpected, err := directories.lifetimeInventory(ctx)
	if err != nil || unexpected {
		return false, err
	}
	bound := make([]string, 0, len(memo.Records))
	for _, record := range memo.Records {
		if filepath.Dir(record.Name) == lifetimeDirectory {
			bound = append(bound, record.Name)
		}
	}
	if !slices.Equal(inventory, bound) {
		return false, nil
	}
	for _, record := range memo.Records {
		if err = ctx.Err(); err != nil {
			return false, err
		}
		digest, digestErr := directories.digest(record.Name)
		if errors.Is(digestErr, os.ErrNotExist) {
			return false, nil
		}
		if digestErr != nil {
			return false, digestErr
		}
		if digest != record.SHA256 {
			return false, nil
		}
	}
	for _, name := range memo.Absent {
		_, digestErr := directories.digest(name)
		if digestErr == nil {
			return false, nil
		}
		if !errors.Is(digestErr, os.ErrNotExist) {
			return false, digestErr
		}
	}
	return true, ctx.Err()
}

// newClosureMemo binds the evidence a canonical proof just validated. The
// caller still holds the task exclusions, so the bound bytes are the proven
// bytes; the candidate's own records are compared to make that explicit.
// newClosureMemo returns nil without error when the lifetime directory holds
// entries a memo cannot bind; the task then keeps using the canonical proof.
func (td *TaskDir) newClosureMemo(ctx context.Context, directories closureMemoDirectories, candidate *connectorClosureCandidate) (*closureMemo, error) {
	if directories.lifetime == nil {
		return nil, fmt.Errorf("%w: lifetime closure has no lifetime directory", task.ErrEvidenceFault)
	}
	memo := &closureMemo{
		SchemaVersion:   closureMemoSchemaVersion,
		RootID:          td.store.RootID,
		TaskID:          td.TaskID,
		Kind:            candidate.kind,
		Reference:       candidate.reference,
		ReferenceSHA256: task.ComputeSHA256(candidate.raw[candidate.reference]),
		Records:         []closureMemoRecord{},
		Absent:          []string{},
	}
	inventory, unexpected, err := directories.lifetimeInventory(ctx)
	if err != nil {
		return nil, err
	}
	if unexpected {
		// The canonical proof does not read unclassified entries, so it can
		// prove closure here, but a memo could not bind them. No memo.
		return nil, nil
	}
	if err = memo.bind(ctx, directories, closureMemoNames(inventory), candidate); err != nil {
		return nil, err
	}
	if err = memo.validate(td.store.RootID, td.TaskID); err != nil {
		return nil, err
	}
	return memo, nil
}

// closureMemoNames lists every fixed record name plus the current lifetime
// inventory, sorted, so each is bound as present or absent.
func closureMemoNames(inventory []string) []string {
	names := make([]string, 0, len(closureMemoPreparedRecords)+len(closureMemoLifetimeRecords)+len(inventory))
	for _, record := range closureMemoPreparedRecords {
		names = append(names, record.name)
	}
	for _, name := range closureMemoLifetimeRecords {
		names = append(names, filepath.Join(lifetimeDirectory, name))
	}
	for _, name := range inventory {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// bind digests each name as present or absent and checks that every record
// the candidate proved is bound with exactly its proven bytes.
func (m *closureMemo) bind(ctx context.Context, directories closureMemoDirectories, names []string, candidate *connectorClosureCandidate) error {
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		digest, err := directories.digest(name)
		if errors.Is(err, os.ErrNotExist) && !closureMemoRequired(name) {
			m.Absent = append(m.Absent, name)
			continue
		}
		if err != nil {
			return err
		}
		if raw, proven := candidate.raw[name]; proven && task.ComputeSHA256(raw) != digest {
			return fmt.Errorf("%w: closure evidence changed under task exclusions", task.ErrEvidenceFault)
		}
		m.Records = append(m.Records, closureMemoRecord{Name: name, SHA256: digest})
	}
	for name := range candidate.raw {
		if !m.binds(name) {
			return fmt.Errorf("%w: closure evidence is not bound", task.ErrEvidenceFault)
		}
	}
	return nil
}

func closureMemoRequired(name string) bool {
	for _, record := range closureMemoPreparedRecords {
		if name == record.name {
			return !record.optional
		}
	}
	return false
}

// recordClosureMemo publishes a new memo create-once. The caller holds
// maintenance SH and the task exclusions, and has observed no existing memo.
// A failed write removes its own stage; a failure of that removal is
// reported separately from the write.
func (td *TaskDir) recordClosureMemo(ctx context.Context, memo *closureMemo) (cleanupErr, writeErr error) {
	data, err := marshalControlRecord(memo)
	if err != nil {
		return nil, err
	}
	_, cleanupErr, writeErr = td.store.stageDerivedReaderOwnedContext(ctx, filepath.Join(td.Dir, lifetimeDirectory), closureMemoName, bytes.NewReader(data), td.store.faultInjector)
	return cleanupErr, writeErr
}
