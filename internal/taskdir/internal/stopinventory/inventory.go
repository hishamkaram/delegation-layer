package stopinventory

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/stagename"
)

const (
	RequestSuffix  = ".request.json"
	ReplySuffix    = ".reply.json"
	ObservedSuffix = ".observed.json"

	// MaxStopRecords bounds one ReadStopRecords inspection. It does not limit
	// stop request creation or remove records; callers receive
	// ErrStopInspectionLimit when a task has more durable requests.
	MaxStopRecords = 64
	// MaxStopInspectionBytes bounds the total encoded request, reply, and
	// observation bytes loaded by one ReadStopRecords inspection.
	MaxStopInspectionBytes = 8 * controlrecord.MaxControlRecordSize
	maxStopRecordEntries   = 3 * MaxStopRecords
)

// ErrStopInspectionLimit reports that a read-only stop inspection exceeded its
// bounded request count or encoded-byte budget.
var ErrStopInspectionLimit = errors.New("stop inspection limit exceeded")

type IDs struct {
	requests, replies, observations map[string]struct{}
	entries                         int
}

func New() IDs {
	return IDs{
		requests:     make(map[string]struct{}),
		replies:      make(map[string]struct{}),
		observations: make(map[string]struct{}),
	}
}

func (ids *IDs) Add(name string) error {
	// A staged file is an in-progress persistence detail. It is not a durable
	// fact and cannot be interpreted as a missing or present stop record.
	if stagename.Recognized(name) {
		return nil
	}
	kind, id, ok := stopRecordName(name)
	if !ok {
		return fmt.Errorf("%w: unexpected stop entry %q", task.ErrEvidenceFault, name)
	}
	if err := stoprecord.ValidateStopRequestID(id); err != nil {
		return fmt.Errorf("%w: invalid stop entry %q", task.ErrEvidenceFault, name)
	}
	if ids.entries >= maxStopRecordEntries {
		return fmt.Errorf("%w: more than %d stop record entries", ErrStopInspectionLimit, maxStopRecordEntries)
	}
	ids.entries++
	switch kind {
	case RequestSuffix:
		if len(ids.requests) >= MaxStopRecords {
			return fmt.Errorf("%w: more than %d stop requests", ErrStopInspectionLimit, MaxStopRecords)
		}
		ids.requests[id] = struct{}{}
	case ReplySuffix:
		ids.replies[id] = struct{}{}
	case ObservedSuffix:
		ids.observations[id] = struct{}{}
	default:
		return fmt.Errorf("%w: unsupported stop entry %q", task.ErrEvidenceFault, name)
	}
	return nil
}

func (ids IDs) Validate() error {
	for id := range ids.replies {
		if _, ok := ids.requests[id]; !ok {
			return fmt.Errorf("%w: stop reply without request %q", taskfault.ErrIdentityMismatch, id)
		}
	}
	for id := range ids.observations {
		if _, ok := ids.requests[id]; !ok {
			return fmt.Errorf("%w: stop observation without request %q", taskfault.ErrIdentityMismatch, id)
		}
	}
	return nil
}

type Budget struct {
	bytes int
}

func (b *Budget) Reserve(data []byte) error {
	if len(data) > MaxStopInspectionBytes-b.bytes {
		return fmt.Errorf("%w: encoded stop evidence exceeds %d bytes", ErrStopInspectionLimit, MaxStopInspectionBytes)
	}
	b.bytes += len(data)
	return nil
}

func stopRecordName(name string) (kind, id string, ok bool) {
	for _, suffix := range []string{RequestSuffix, ReplySuffix, ObservedSuffix} {
		if strings.HasSuffix(name, suffix) {
			id = strings.TrimSuffix(name, suffix)
			if id == "" {
				return "", "", false
			}
			return suffix, id, true
		}
	}
	return "", "", false
}

func (recordIDs IDs) Requests() []string {
	ids := make([]string, 0, len(recordIDs.requests))
	for id := range recordIDs.requests {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
func (ids IDs) HasReply(id string) bool       { _, ok := ids.replies[id]; return ok }
func (ids IDs) HasObservation(id string) bool { _, ok := ids.observations[id]; return ok }
func (ids IDs) Empty() bool                   { return ids.entries == 0 && len(ids.requests) == 0 }
