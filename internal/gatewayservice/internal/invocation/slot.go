// Package invocation owns the profile-bound GUI upgrade slot and its retained records.
package invocation

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/retired"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/guijournal"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/liveness"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/privatemode"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

type journal struct {
	profile string
	barrier func(string) error
}

// Reader exposes only passive record and path observations.
type Reader struct{ journal }

// Slot effects run under the manager's profile coordination or the child's lease.
type Slot struct{ journal }

func New(profile string, barrier func(string) error) Slot {
	if barrier == nil {
		barrier = guijournal.Barrier
	}
	return Slot{journal{profile: profile, barrier: barrier}}
}

func Inspect(profile string) Reader { return Reader{journal{profile: profile}} }

// A rename can be visible before its directory barrier succeeds. Acting
// callers prove each positive read before deriving authority from it. The
// passive reader cannot mutate the slot or grant a claim.
func (m journal) prove(directory string) error {
	if m.barrier == nil {
		return nil
	}
	return m.barrier(directory)
}

type reference struct {
	Invocation string `json:"invocation"`
}

func (m journal) Path() string { return filepath.Join(m.profile, ".gui-upgrade") }

func (m journal) Record(id string) string { return filepath.Join(m.Path(), id) }

func (m journal) File(r guiupgrade.Request, name string) string {
	return filepath.Join(m.Record(r.Invocation), name)
}

func (m journal) Active() (guiupgrade.Request, bool, error) {
	if err := guijournal.Directory(m.Path()); task.RecordAbsent(err) {
		return guiupgrade.Request{}, false, nil
	} else if err != nil {
		return guiupgrade.Request{}, false, err
	}
	ref, err := guijournal.ReadJSON[reference](filepath.Join(m.Path(), "active.json"))
	if task.RecordAbsent(err) {
		return guiupgrade.Request{}, false, nil
	}
	if err != nil || !guiupgrade.InvocationID(ref.Invocation) {
		return guiupgrade.Request{}, false, errors.Join(guiupgrade.ErrRecord, err)
	}
	if err = m.prove(m.Path()); err != nil {
		return guiupgrade.Request{}, false, err
	}
	request, err := m.Request(ref.Invocation)
	return request, true, err
}

func (m journal) Request(id string) (guiupgrade.Request, error) {
	if !guiupgrade.InvocationID(id) {
		return guiupgrade.Request{}, guiupgrade.ErrRecord
	}
	if err := guijournal.Directory(m.Record(id)); err != nil {
		return guiupgrade.Request{}, err
	}
	request, err := guijournal.ReadJSON[guiupgrade.Request](filepath.Join(m.Record(id), "request.json"))
	if err != nil {
		return request, err
	}
	if err = request.Validate(); err != nil || request.Invocation != id || request.Profile != m.profile {
		return request, errors.Join(guiupgrade.ErrRecord, err)
	}
	if err = m.prove(m.Record(id)); err != nil {
		return guiupgrade.Request{}, err
	}
	return request, nil
}

func (m Slot) Stage(request guiupgrade.Request) error {
	if err := os.Mkdir(m.Path(), 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := guijournal.Directory(m.Path()); err != nil {
		return err
	}
	if err := m.barrier(m.profile); err != nil {
		return err
	}
	if err := m.CleanStaging(); err != nil {
		return err
	}
	if err := os.Mkdir(m.Record(request.Invocation), 0o700); err != nil {
		return err
	}
	if err := guijournal.WriteJSON(m.File(request, "request.json"), request); err != nil {
		return err
	}
	return m.barrier(m.Path())
}

// Unreferenced staging records have no launch authority. A claimed/attempted
// record is retired only with its durable cleanup proof, never from absence.
func (m Slot) CleanStaging() (resultErr error) {
	active, found, err := m.Active()
	if err != nil {
		return err
	}
	directory, err := os.Open(m.Path())
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	entries, err := directory.ReadDir(5)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if len(entries) == 5 {
		return guiupgrade.ErrRecord
	}
	for _, entry := range entries {
		if entry.Name() == "active.json" || found && entry.Name() == active.Invocation {
			continue
		}
		if err = m.cleanEntry(entry.Name(), active, found); err != nil {
			return err
		}

	}
	return m.barrier(m.Path())
}

func (m Slot) cleanEntry(name string, active guiupgrade.Request, found bool) error {
	if guijournal.PublicationName(name) {
		path := filepath.Join(m.Path(), name)
		info, err := os.Lstat(path)
		if err != nil || privatemode.Unit(info, os.Getuid()) != nil {
			return errors.Join(guiupgrade.ErrRecord, err)
		}
		return os.Remove(path)
	}
	if name == "active.next" {
		if _, err := guijournal.ReadJSON[reference](filepath.Join(m.Path(), name)); err != nil {
			return err
		}
		return os.Remove(filepath.Join(m.Path(), name))
	}
	return m.cleanOrphan(name, active, found)
}

func (m Slot) cleanOrphan(id string, active guiupgrade.Request, activeFound bool) error {
	if !guiupgrade.InvocationID(id) {
		return guiupgrade.ErrRecord
	}
	if err := guijournal.Directory(m.Record(id)); err != nil {
		return err
	}
	request := guiupgrade.Request{Invocation: id}
	attempted, err := m.Marker(request, "attempted")
	if err != nil {
		return err
	}
	claimed, err := m.Marker(request, "claim")
	if err != nil {
		return err
	}
	cleaned, err := m.Marker(request, "cleaned")
	if err != nil || (attempted || claimed) && !cleaned {
		return errors.Join(guiupgrade.ErrUnknown, err)
	}
	if attempted || claimed {
		if err = m.validateRetiredSeed(id, active, activeFound); err != nil {
			return err
		}
	}
	return m.Remove(id)
}

func (m Slot) validateRetiredSeed(id string, active guiupgrade.Request, activeFound bool) error {
	request, err := m.Request(id)
	if err != nil {
		return err
	}
	if !activeFound || active.Root != request.Root || active.ExpectedRoot != request.ExpectedRoot {
		return guiupgrade.ErrRecord
	}
	if _, found, proofErr := m.NotStarted(request); proofErr != nil {
		return proofErr
	} else if found {
		return m.validateRetiredNoStart(request, active)
	}
	result, found, err := m.Result(request)
	if err != nil || !found {
		return errors.Join(guiupgrade.ErrRecord, err)
	}
	allowed, transitionErr := guiupgrade.InitialRetainedCurrentTransition(request, active, result)
	if transitionErr != nil {
		return transitionErr
	}
	if allowed {
		complete, markerErr := m.MarkersComplete(request)
		if markerErr != nil {
			return markerErr
		}
		if !complete {
			return guiupgrade.ErrRecord
		}
	}
	return retired.AfterResult(request, active, result)
}

func (m Slot) validateRetiredNoStart(previous, active guiupgrade.Request) error {
	if err := m.ValidateReleasedNoClaim(previous); err != nil {
		return err
	}
	return retired.AfterNoStart(previous, active)
}

func (m Slot) PublishActive(request guiupgrade.Request) error {
	next := filepath.Join(m.Path(), "active.next")
	if err := guijournal.WriteJSON(next, reference{Invocation: request.Invocation}); err != nil {
		return err
	}
	if err := os.Rename(next, filepath.Join(m.Path(), "active.json")); err != nil {
		return err
	}
	return m.barrier(m.Path())
}

func (m journal) Marker(request guiupgrade.Request, name string) (bool, error) {
	ref, err := guijournal.ReadJSON[reference](m.File(request, name))
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil || ref.Invocation != request.Invocation {
		return false, errors.Join(guiupgrade.ErrRecord, err)
	}
	if err = m.prove(m.Record(request.Invocation)); err != nil {
		return false, err
	}
	return true, nil
}

func (m Slot) CreateMarker(request guiupgrade.Request, name string) error {
	return guijournal.WriteJSON(m.File(request, name), reference{Invocation: request.Invocation})
}

func (m Slot) WriteMarker(request guiupgrade.Request, name string) error {
	err := m.CreateMarker(request, name)
	if errors.Is(err, os.ErrExist) {
		_, err = m.Marker(request, name)
	}
	return err
}

func (m journal) Result(request guiupgrade.Request) (guiupgrade.Result, bool, error) {
	result, err := guijournal.ReadJSON[guiupgrade.Result](m.File(request, "result.json"))
	if task.RecordAbsent(err) {
		return result, false, nil
	}
	if err != nil {
		return result, false, err
	}
	if err = m.prove(m.Record(request.Invocation)); err != nil {
		return guiupgrade.Result{}, false, err
	}
	return result, true, result.Validate(request)
}

func (m Slot) Remove(id string) error {
	if !guiupgrade.InvocationID(id) {
		return guiupgrade.ErrRecord
	}
	directory := m.Record(id)
	if err := guijournal.Directory(directory); err != nil {
		return err
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	identities := make(map[string]os.FileInfo, len(entries))
	for _, entry := range entries {
		info, statErr := os.Lstat(filepath.Join(directory, entry.Name()))
		if statErr != nil || !guijournal.OwnedName(entry.Name()) || privatemode.Unit(info, os.Getuid()) != nil {
			return errors.Join(guiupgrade.ErrRecord, statErr)
		}
		identities[entry.Name()] = info
	}
	for _, entry := range entries {
		current, statErr := os.Lstat(filepath.Join(directory, entry.Name()))
		if statErr != nil || !os.SameFile(identities[entry.Name()], current) {
			return errors.Join(guiupgrade.ErrRecord, statErr)
		}
		if err = os.Remove(filepath.Join(directory, entry.Name())); err != nil {
			return err
		}
	}
	if err = os.Remove(directory); err != nil {
		return err
	}
	return m.barrier(m.Path())
}

type Outcome struct {
	Result    guiupgrade.Result
	Proof     guiupgrade.NotStartedProof
	HasResult bool
	HasProof  bool
}

// Committed reads both bounded terminal transports. The caller's
// earlier absence is dated; conflicting publications are always invalid.
func (m journal) Committed(request guiupgrade.Request) (Outcome, error) {
	result, hasResult, resultErr := m.Result(request)
	proof, hasProof, proofErr := m.NotStarted(request)
	outcome := Outcome{Result: result, Proof: proof, HasResult: hasResult, HasProof: hasProof}
	err := errors.Join(resultErr, proofErr)
	if hasResult && hasProof {
		err = errors.Join(guiupgrade.ErrRecord, err)
	}
	return outcome, err
}

func (m journal) NotStarted(request guiupgrade.Request) (guiupgrade.NotStartedProof, bool, error) {
	proof, err := guijournal.ReadJSON[guiupgrade.NotStartedProof](m.File(request, "not_started"))
	if task.RecordAbsent(err) {
		return proof, false, nil
	}
	if err != nil {
		return proof, false, err
	}
	if err = m.prove(m.Record(request.Invocation)); err != nil {
		return guiupgrade.NotStartedProof{}, false, err
	}
	return proof, true, proof.Validate(request)
}

func (m Slot) ValidateNoClaim(request guiupgrade.Request) error {
	claimed, err := m.Marker(request, "claim")
	if err != nil || claimed {
		return errors.Join(guiupgrade.ErrUnknown, err)
	}
	_, result, err := m.Result(request)
	if err != nil || result {
		return errors.Join(guiupgrade.ErrRecord, err)
	}
	return nil
}

func (m Slot) ValidateReleasedNoClaim(request guiupgrade.Request) error {
	if err := m.ValidateNoClaim(request); err != nil {
		return errors.Join(guiupgrade.ErrRecord, err)
	}
	released, err := liveness.Released(m.File(request, "alive"))
	if err != nil {
		return errors.Join(guiupgrade.ErrRecord, err)
	}
	if !released {
		return guiupgrade.ErrUnknown
	}
	return nil
}

func (m Slot) PublishNotStarted(request guiupgrade.Request, proof guiupgrade.NotStartedProof) error {
	return liveness.WithNoStart(m.File(request, "alive"), func() error {
		if err := m.ValidateNoClaim(request); err != nil {
			return err
		}
		return guijournal.WriteJSON(m.File(request, "not_started"), proof)
	})
}

func (m Slot) ValidateActive(request guiupgrade.Request) error {
	active, found, err := m.Active()
	if err != nil || !found || active != request {
		return errors.Join(guiupgrade.ErrRecord, err)
	}
	attempted, err := m.Marker(request, "attempted")
	if err != nil || !attempted {
		return errors.Join(guiupgrade.ErrRecord, err)
	}
	return nil
}

func (m journal) MarkersComplete(request guiupgrade.Request) (bool, error) {
	complete := true
	for _, name := range []string{"attempted", "claim", "joined", "cleaned"} {
		found, err := m.Marker(request, name)
		if err != nil {
			return false, err
		}
		complete = complete && found
	}
	return complete, nil
}
