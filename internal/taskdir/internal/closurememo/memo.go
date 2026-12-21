package closurememo

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/launchset"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/launchinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
)

// The closure memo is a derived acceleration record, never authority. Its
// owner is taskdir: it is written only after the canonical closure proof
// succeeded under the task exclusions, and read only under those exclusions.
// It binds the exact bytes the canonical proof validated, so an unchanged
// binding reproduces the same proof without re-running the validators. Any
// mismatch falls back to the canonical proof; the memo never grants closure
// on its own and never overrides canonical evidence.
//
// SchemaVersion must change whenever canonical closure validation
// changes what it accepts. The version is part of the file name, so each
// version reads and writes only its own memo: another version's memo is
// ignored rather than treated as invalid, and upgrades or downgrades never
// fail closed on a memo they did not write.
const (
	SchemaVersion = 2
	Name          = "closure-verified.v2.json"
	namePrefix    = "closure-verified.v"
	nameSuffix    = ".json"
)

// IsName reports whether name is the memo of any schema version.
func IsName(name string) bool {
	version, found := strings.CutPrefix(name, namePrefix)
	if !found {
		return false
	}
	version, found = strings.CutSuffix(version, nameSuffix)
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

// preparedRecords are the task-directory records the canonical
// prepared-set validation reads. Optional guards bind their absence too.
var preparedRecords = []struct {
	name     string
	limit    int64
	optional bool
}{
	{"brief.md", task.MaxBriefSize, false},
	{"task.json", controlrecord.MaxControlRecordSize, false},
	{"meta.json", controlrecord.MaxControlRecordSize, false},
	{"submit.json", controlrecord.MaxControlRecordSize, true},
	{"provider.start", controlrecord.MaxControlRecordSize, true},
}

// lifetimeRecords are the fixed lifetime evidence names. Launch
// records are bound by exact inventory in addition to these.
var lifetimeRecords = []string{
	lifetimepath.IntentName,
	lifetimepath.RegistrationName,
	lifetimepath.WorkerName,
	lifetimepath.WorkerWaitName,
	lifetimepath.TerminationName,
}

type Memo struct {
	SchemaVersion   int                                   `json:"schema_version"`
	RootID          string                                `json:"root_id"`
	TaskID          string                                `json:"task_id"`
	Kind            executionclosure.ConnectorClosureKind `json:"kind"`
	Reference       string                                `json:"reference"`
	ReferenceSHA256 string                                `json:"reference_sha256"`
	Records         []Record                              `json:"records"`
	Absent          []string                              `json:"absent"`
}

type Record struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

// Eligible admits only monotonic lifetime closures. A never-started
// proof depends on the continued absence of execution evidence and is excluded.
func Eligible(kind executionclosure.ConnectorClosureKind) bool {
	switch kind {
	case executionclosure.ConnectorClosureRegisteredNative, executionclosure.ConnectorClosureRegisteredRecovered,
		executionclosure.ConnectorClosureLegacyPreviousBoot, executionclosure.ConnectorClosureUnregisteredRecovered:
		return true
	case executionclosure.ConnectorClosureNeverStarted:
		return false
	}
	return false
}

// Validate checks the memo's own shape and identity before any comparison.
func (m *Memo) Validate(rootID, taskID string) error {
	if m.SchemaVersion != SchemaVersion || m.RootID != rootID || m.TaskID != taskID || !Eligible(m.Kind) {
		return fmt.Errorf("%w: closure memo identity mismatch", task.ErrEvidenceFault)
	}
	if err := taskdigest.ValidateSHA256(m.ReferenceSHA256); err != nil {
		return prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("closure memo reference digest: %w", err))
	}
	if len(m.Records) == 0 || uint64(len(m.Records)) > launchset.MaxLifetimeLaunches+uint64(len(preparedRecords)+len(lifetimeRecords)) {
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
func (m *Memo) validateRecords() error {
	referenced := false
	for index, record := range m.Records {
		if index > 0 && m.Records[index-1].Name >= record.Name {
			return fmt.Errorf("%w: closure memo records are not strictly sorted", task.ErrEvidenceFault)
		}
		if !Bindable(record.Name) {
			return fmt.Errorf("%w: closure memo binds unexpected record", task.ErrEvidenceFault)
		}
		if err := taskdigest.ValidateSHA256(record.SHA256); err != nil {
			return prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("closure memo record digest: %w", err))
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
func (m *Memo) validateAbsences() error {
	for index, name := range m.Absent {
		if index > 0 && m.Absent[index-1] >= name {
			return fmt.Errorf("%w: closure memo absences are not strictly sorted", task.ErrEvidenceFault)
		}
		if !Bindable(name) {
			return fmt.Errorf("%w: closure memo absence is unexpected", task.ErrEvidenceFault)
		}
		if m.Binds(name) {
			return fmt.Errorf("%w: closure memo binds a record as both present and absent", task.ErrEvidenceFault)
		}
	}
	return nil
}

// Binds reports whether name is a present record. Records are sorted.
func (m *Memo) Binds(name string) bool {
	_, found := slices.BinarySearchFunc(m.Records, name, func(record Record, target string) int {
		return strings.Compare(record.Name, target)
	})
	return found
}

// validateCoverage requires every fixed record the canonical proof reads to
// be bound as present or absent, and every mandatory prepared record to be
// present, so an incomplete memo can never skip a record the proof checks.
func (m *Memo) validateCoverage() error {
	for _, record := range preparedRecords {
		if !m.Binds(record.name) && (!record.optional || !slices.Contains(m.Absent, record.name)) {
			return fmt.Errorf("%w: closure memo does not bind %s", task.ErrEvidenceFault, record.name)
		}
	}
	for _, name := range lifetimeRecords {
		name = filepath.Join(lifetimepath.Directory, name)
		if !m.Binds(name) && !slices.Contains(m.Absent, name) {
			return fmt.Errorf("%w: closure memo does not bind %s", task.ErrEvidenceFault, name)
		}
	}
	return nil
}

// Bindable admits only names the canonical proof reads.
func Bindable(name string) bool {
	for _, record := range preparedRecords {
		if name == record.name {
			return true
		}
	}
	directory, base := filepath.Split(name)
	if directory != lifetimepath.Directory+string(filepath.Separator) {
		return false
	}
	if slices.Contains(lifetimeRecords, base) {
		return true
	}
	_, launch, err := launchinventory.Task().Parse(base)
	return launch && err == nil
}

func Limit(name string) int64 {
	for _, record := range preparedRecords {
		if name == record.name {
			return record.limit
		}
	}
	return controlrecord.MaxControlRecordSize
}

// Names lists every fixed record name plus the current lifetime
// inventory, sorted, so each is bound as present or absent.
func Names(inventory []string) []string {
	names := make([]string, 0, len(preparedRecords)+len(lifetimeRecords)+len(inventory))
	for _, record := range preparedRecords {
		names = append(names, record.name)
	}
	for _, name := range lifetimeRecords {
		names = append(names, filepath.Join(lifetimepath.Directory, name))
	}
	for _, name := range inventory {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func Required(name string) bool {
	for _, record := range preparedRecords {
		if name == record.name {
			return !record.optional
		}
	}
	return false
}

func (memo *Memo) MatchesInventory(inventory []string) bool {
	bound := make([]string, 0, len(memo.Records))
	for _, record := range memo.Records {
		if filepath.Dir(record.Name) == lifetimepath.Directory {
			bound = append(bound, record.Name)
		}
	}
	return slices.Equal(inventory, bound)
}
