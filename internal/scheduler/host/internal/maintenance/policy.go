// Package maintenance owns one scheduler root's saved retention policy.
// The host's exclusive H lease protects all reads and transitions. Session
// identity is handover evidence only, never permission to start a new cycle.
package maintenance

import (
	"cmp"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/retention"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/wire"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	"github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

const version = 1

// transferJoined is consumable once. An empty disposition on a runnable
// policy cannot distinguish a lost session from an unrecorded pause.
const transferJoined = "joined"

var errUnfinished = errors.New("retention completion unconfirmed; review prior retirement evidence and disable retention before re-enabling")

// Owner binds one host to the root and any authenticated replacement intent.
// An empty prior identifies a normal start. An empty source on a replacement
// is the old age-only contract, never a request to adopt a saved policy.
type Owner struct {
	RootID    string
	Epoch     string
	Prior     string
	Operation string
	Source    hostretention.Source
}

// Only Saved can enable an ordinary start. In particular, the session
// fingerprint cannot be read back as a temporary retention duration.
type state struct {
	Version        int                  `json:"version"`
	RootID         string               `json:"root_id"`
	Epoch          string               `json:"epoch"`
	Prior          string               `json:"prior,omitempty"`
	Operation      string               `json:"operation,omitempty"`
	Legacy         bool                 `json:"legacy,omitempty"`
	Source         hostretention.Source `json:"source"`
	OverrideDigest string               `json:"override_digest,omitempty"`
	Saved          *policy              `json:"saved,omitempty"`
	Temporary      *policy              `json:"temporary,omitempty"`
	Transfer       string               `json:"transfer,omitempty"`
}

// A temporary session stores progress only. Its effective age must come
// from the authenticated handoff, never from this record.
type policy struct {
	OlderThan string             `json:"older_than,omitempty"`
	Started   string             `json:"started_at,omitempty"`
	Last      *wire.RetentionRun `json:"last_run,omitempty"`
}

// A checksum catches accidental edits that are still well-formed, such as a
// changed duration or a missing pause. Access control comes from the store.
type record struct {
	State    state  `json:"state"`
	Checksum string `json:"checksum"`
}

func seal(s state) (record, error) {
	data, err := controlrecord.MarshalCanonical(s)
	if err != nil {
		return record{}, err
	}
	return record{State: s, Checksum: digest.ComputeSHA256(data)}, nil
}

func (r record) validate(rootID string) error {
	s := r.State
	expected, err := seal(s)
	if err != nil {
		return err
	}
	if expected.Checksum != r.Checksum || s.Version != version || s.RootID != rootID || recordid.ValidateTaskID(s.Epoch) != nil {
		return hostretention.ErrInvalid
	}
	if !s.validBinding() || !s.validTransfer() {
		return hostretention.ErrInvalid
	}
	if s.Saved != nil {
		if _, err = retention.ParseAge(s.Saved.OlderThan); err != nil {
			return err
		}
		if _, err = s.Saved.progress(); err != nil {
			return err
		}
	}
	if s.Temporary != nil {
		_, err = s.Temporary.progress()
	}
	return err
}

func (s state) validTransfer() bool {
	switch s.Transfer {
	case "":
		return true
	case transferJoined, hostretention.StartUnconfirmed, hostretention.ObservationUnconfirmed, hostretention.UpgradeUnverified:
		return s.active().runnable()
	default:
		return false
	}
}

func (s state) validBinding() bool {
	if (s.Prior == "") != (s.Operation == "") || s.Prior != "" && (s.Epoch == s.Prior || recordid.ValidateTaskID(s.Prior) != nil) {
		return false
	}
	if s.Legacy && (s.Prior == "" || s.Source == hostretention.Saved) {
		return false
	}
	if s.Source == hostretention.Temporary {
		return digest.ValidateSHA256(s.OverrideDigest) == nil && s.Temporary != nil && s.Temporary.OlderThan == ""
	}
	return s.OverrideDigest == "" && s.Temporary == nil &&
		(s.Source == hostretention.Off || s.Source == hostretention.Saved && s.Saved != nil)
}

func (s state) active() *policy {
	if s.Source == hostretention.Saved {
		return s.Saved
	}
	if s.Source == hostretention.Temporary {
		return s.Temporary
	}
	return nil
}

func (p *policy) runnable() bool {
	return p != nil && p.Started == "" && (p.Last == nil || p.Last.Outcome != hostretention.Fault)
}

func (p policy) progress() (*hostretention.Run, error) {
	if p.Started != "" {
		start, err := time.Parse(time.RFC3339Nano, p.Started)
		if err != nil || start.IsZero() {
			return nil, hostretention.ErrInvalid
		}
	}
	if p.Last == nil {
		return nil, nil
	}
	last, err := p.Last.Value()
	if err != nil || !hostretention.ValidRun(*last) || p.Started != "" && last.Outcome == hostretention.Fault {
		return nil, hostretention.ErrInvalid
	}
	return last, nil
}

func (owner Owner) validate(req hostretention.Request) error {
	if req.Save && req.OlderThan == "" || req.Disable && req.OlderThan != "" || owner.Prior != "" && (req.Save || req.Disable) {
		return hostretention.ErrInvalid
	}
	if req.OlderThan != "" {
		_, err := retention.ParseAge(req.OlderThan)
		return err
	}
	return nil
}

func choose(previous state, owner Owner, req hostretention.Request) (state, string, error) {
	if err := owner.validate(req); err != nil {
		return state{}, "", err
	}
	next := state{Version: version, RootID: owner.RootID, Epoch: owner.Epoch, Prior: owner.Prior, Operation: owner.Operation, Saved: previous.Saved}
	switch {
	case owner.Prior != "":
		if err := next.restore(previous, owner, req.OlderThan); err != nil {
			return state{}, "", err
		}
	case req.Disable:
		next.Source, next.Saved = hostretention.Off, nil
	case previous.Saved != nil && previous.Saved.Started != "" && req.OlderThan != "":
		return state{}, "", errUnfinished
	case req.Save:
		next.Source = hostretention.Saved
		saved, err := save(previous.Saved, req.OlderThan)
		if err != nil {
			return state{}, "", err
		}
		next.Saved = saved
	case req.OlderThan != "":
		next.Source = hostretention.Temporary
	case next.Saved != nil:
		next.Source = hostretention.Saved
	default:
		next.Source = hostretention.Off
	}
	return next.bindAge(req.OlderThan)
}

func (next state) bindAge(olderThan string) (state, string, error) {
	switch next.Source {
	case hostretention.Saved:
		return next, next.Saved.OlderThan, nil
	case hostretention.Temporary:
		next.OverrideDigest = digest.ComputeSHA256([]byte(olderThan))
		if next.Temporary == nil {
			next.Temporary = &policy{}
		}
		return next, olderThan, nil
	case hostretention.Off:
		return next, "", nil
	default:
		return state{}, "", hostretention.ErrInvalid
	}
}

func save(old *policy, olderThan string) (*policy, error) {
	fresh := &policy{OlderThan: olderThan}
	if old == nil || old.Last == nil || old.Last.Outcome == hostretention.Fault {
		return fresh, nil
	}
	// Both values have already passed ParseAge. Equivalent spellings must not
	// turn a repeated save into an extra deletion.
	before, err := retention.ParseAge(old.OlderThan)
	if err != nil {
		return nil, err
	}
	after, err := retention.ParseAge(olderThan)
	if err != nil {
		return nil, err
	}
	if before == after {
		fresh.Last = old.Last
	}
	return fresh, nil
}

func (s *state) restore(previous state, owner Owner, age string) error {
	// A crash may leave an authenticated replacement whose epoch the
	// installation coordinator did not yet save. The journal independently
	// validates the previous epoch, operation, stop fence and replacement.
	same := previous.Epoch == owner.Prior
	replay := previous.Prior == owner.Prior && previous.Operation == owner.Operation
	s.Source = owner.Source
	if s.Source == "" {
		if (same || replay) && (!previous.Legacy || previous.Operation != owner.Operation) {
			return protocol.ErrIdentity
		}
		s.Legacy = true
		s.Source = hostretention.Off
		if age != "" {
			s.Source = hostretention.Temporary
		}
		if !same && !replay {
			return nil
		}
	}
	if !same && !replay || !previous.matches(s.Source, age) {
		return protocol.ErrIdentity
	}
	s.Temporary = previous.Temporary
	// Durable starts and faults already force a pause. Otherwise only a
	// joined predecessor can clear the handoff for this one replacement.
	if previous.active().runnable() && previous.Transfer != transferJoined {
		s.Transfer = cmp.Or(previous.Transfer, hostretention.UpgradeUnverified)
	}
	return nil
}

func (s state) matches(source hostretention.Source, age string) bool {
	if source != s.Source || !source.Matches(age) {
		return false
	}
	switch source {
	case hostretention.Saved:
		return s.Saved != nil && s.Saved.OlderThan == age
	case hostretention.Temporary:
		return s.OverrideDigest == digest.ComputeSHA256([]byte(age))
	case hostretention.Off:
		return true
	default:
		return false
	}
}
