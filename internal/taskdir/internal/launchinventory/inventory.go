package launchinventory

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/launchset"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/dirscan"
)

const (
	lifetimeLaunchSuffix         = ".launch.json"
	lifetimeLaunchSequenceDigits = 20
)

// Naming is one store's launch record file name shape:
// prefix, a 20-digit zero-padded sequence, then suffix.
type Naming struct {
	prefix string
	suffix string
}

func Task() Naming {
	return Naming{suffix: lifetimeLaunchSuffix}
}

func Control() Naming {
	return Naming{prefix: controlpath.LaunchPrefix, suffix: controlpath.LaunchSuffix}
}

// Parse reports whether name has this store's launch shape and, if so, its
// sequence. A launch-shaped name that is not a canonical sequence, or whose
// sequence lies outside the shared namespace, is refused rather than ignored.
func (n Naming) Parse(name string) (uint64, bool, error) {
	if !strings.HasPrefix(name, n.prefix) || !strings.HasSuffix(name, n.suffix) || len(name) < len(n.prefix)+len(n.suffix) {
		return 0, false, nil
	}
	digits := name[len(n.prefix) : len(name)-len(n.suffix)]
	sequence, err := strconv.ParseUint(digits, 10, 64)
	if len(digits) != lifetimeLaunchSequenceDigits || err != nil {
		return 0, true, fmt.Errorf("%w: malformed lifetime launch record name %q", taskfault.ErrIdentityMismatch, name)
	}
	if err = launchset.ValidateLifetimeLaunchSequence(sequence); err != nil {
		return 0, true, err
	}
	return sequence, true, nil
}

func TaskName(sequence uint64) string {
	return fmt.Sprintf("%020d%s", sequence, lifetimeLaunchSuffix)
}

// Scan collects launch sequences from an opened
// directory, which the shared scanner closes. Sequences are returned only
// when neither a refusal nor a fault was seen.
func Scan(ctx context.Context, dir dirscan.Directory, naming Naming) (sequences []uint64, refusal, err error) {
	inventory := lifetimeLaunchInventory{naming: naming}
	canceled := func() error {
		if ctx == nil {
			return context.Canceled
		}
		return ctx.Err()
	}
	err = dirscan.Scan(canceled, dir, inventory.visit)
	if inventory.refusal != nil || err != nil {
		return nil, inventory.refusal, err
	}
	slices.Sort(inventory.sequences)
	return inventory.sequences, nil, nil
}

// lifetimeLaunchInventory retains only launch names, and the first verdict
// on a listed name.
type lifetimeLaunchInventory struct {
	naming    Naming
	sequences []uint64
	refusal   error
}

// visit keeps the first verdict on a listed name and retains nothing after
// it. The scan continues so a directory fault still surfaces as a fault, not
// inside the verdict.
func (i *lifetimeLaunchInventory) visit(name string) error {
	if i.refusal == nil {
		i.refusal = i.admit(name)
	}
	return nil
}

// admit refuses a malformed name or a count beyond the shared namespace as
// soon as it is seen.
func (i *lifetimeLaunchInventory) admit(name string) error {
	sequence, launch, err := i.naming.Parse(name)
	if err != nil || !launch {
		return err
	}
	if uint64(len(i.sequences)) >= launchset.MaxLifetimeLaunches {
		i.sequences = nil
		return fmt.Errorf("%w: more than %d lifetime launches", task.ErrEvidenceFault, launchset.MaxLifetimeLaunches)
	}
	i.sequences = append(i.sequences, sequence)
	return nil
}

// Set is one reader's complete contiguous launch set and the
// local capacity those persisted winners use. It is derived per read and never
// stored.
type Set struct {
	records  []lifetimerecord.LifetimeLaunchRecord
	capacity launchset.LifetimeLaunchCapacity
}

// Add counts a verified record before appending it.
func (s *Set) Add(record *lifetimerecord.LifetimeLaunchRecord) error {
	if err := s.capacity.Add(record); err != nil {
		return err
	}
	s.records = append(s.records, *record)
	return nil
}

// RequireContiguous admits only the complete set 1..N. A gap,
// including one followed by later records, is an identity mismatch.
func RequireContiguous(sequences []uint64) error {
	for index, sequence := range sequences {
		if sequence != uint64(index+1) {
			return fmt.Errorf("%w: lifetime launch sequence %d is not contiguous", taskfault.ErrIdentityMismatch, sequence)
		}
	}
	return nil
}

// Missing reports a launch that the inventory listed
// but that vanished before its open as an evidence fault, so no store reads a
// partial launch set as an absent one. Other errors are returned unchanged.
func Missing(name string, err error) error {
	if !task.RecordAbsent(err) {
		return err
	}
	return prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("inventoried lifetime launch %s is missing: %w", name, err))
}

func NewSet(count int) Set {
	return Set{records: make([]lifetimerecord.LifetimeLaunchRecord, 0, count)}
}

// Records returns this read's verified winners, in order.
func (s Set) Records() []lifetimerecord.LifetimeLaunchRecord { return s.records }

// Reserve counts a new launch before publication. A task reader can also
// retry an existing sequence, which the verified set already includes.
func (s *Set) Reserve(candidate *lifetimerecord.LifetimeLaunchRecord) error {
	return s.capacity.Add(candidate)
}

func (s *Set) ReserveTask(candidate *lifetimerecord.LifetimeLaunchRecord) error {
	if candidate.Sequence <= uint64(len(s.records)) {
		return nil
	}
	return s.Reserve(candidate)
}
