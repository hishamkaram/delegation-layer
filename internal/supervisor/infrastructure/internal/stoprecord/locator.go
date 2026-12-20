package stoprecord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/rootidentity"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// This passive view owns no serving or process authority. Only stop reads this
// stable common projection; ordinary startup readers retain strict schemas.
type Locator struct {
	Pin               taskdir.RootPin
	Reference         infrastartup.StartupReference
	Assumption        infrastartup.StartupAssumption
	Publication       infrastartup.OwnerPublication
	PublicationSHA256 string
	BootID            string
	ServingReleased   bool
	SettledAbsent     bool
}

type stopIntentRecord struct {
	Sequence uint64          `json:"sequence"`
	Epoch    string          `json:"epoch"`
	Inputs   json.RawMessage `json:"inputs"`
}

type stopRootInputs struct {
	Root       string `json:"root"`
	RootID     string `json:"root_id"`
	RootDevice uint64 `json:"root_device"`
	RootInode  uint64 `json:"root_inode"`
	BootID     string `json:"boot_id"`
}

type stopAssumptionRecord struct {
	Startup json.RawMessage `json:"startup"`
	Process json.RawMessage `json:"process"`
	UID     int             `json:"uid"`
}

type stopPublicationRecord struct {
	Protocol         json.RawMessage `json:"protocol"`
	Startup          json.RawMessage `json:"startup"`
	AssumptionSHA256 string          `json:"assumption_sha256"`
	Endpoint         json.RawMessage `json:"endpoint"`
}

type stopSettlementRecord struct {
	Protocol          json.RawMessage          `json:"protocol"`
	Startup           json.RawMessage          `json:"startup"`
	AssumptionSHA256  string                   `json:"assumption_sha256"`
	PublicationSHA256 string                   `json:"publication_sha256"`
	ObservedBootID    string                   `json:"observed_boot_id"`
	SettledAt         string                   `json:"settled_at"`
	Reason            startupsettlement.Reason `json:"reason"`
}

// Unknown fields are deliberately ignored only here. The closed set of stop
// projections requires exact spelling and nonnull known fields, while checking
// duplicate aliases and bounded JSON structure before decoding any projection.
func decodeOwnerStopObject[T stopIntentRecord | stopRootInputs | stopAssumptionRecord | stopPublicationRecord | stopSettlementRecord | infrastartup.StartupReference | infrastartup.ProcessIdentity | infrastartup.EndpointIdentity](data []byte, required ...string) (record T, resultErr error) {
	if err := controlrecord.ValidateJSONStructure(data); err != nil {
		return record, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return record, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	for _, name := range required {
		value, present := fields[name]
		if !present || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return record, infraorigin.ErrIdentity
		}
	}
	if err := json.Unmarshal(data, &record); err != nil {
		return record, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	return record, nil
}

func ReadLatest(ctx context.Context, reader *taskdir.ReadOnlyStore) (Locator, bool, error) {
	if ctx == nil || reader == nil {
		return Locator{}, false, os.ErrInvalid
	}
	pin, err := reader.PinRootContext(ctx)
	if err != nil {
		return Locator{}, false, err
	}
	sequence, err := latestOwnerStopSequence(ctx, reader)
	if err != nil || sequence == 0 {
		return Locator{}, false, err
	}
	snapshot, err := ReadSnapshot(ctx, reader, pin, sequence)
	if err != nil {
		return Locator{}, true, err
	}
	if err = VerifyLatest(ctx, reader, snapshot.Locator, snapshot.Names, snapshot.Records); err != nil {
		return Locator{}, true, err
	}
	return snapshot.Locator, true, nil
}

// Snapshot is a detached, caller-owned read. It confers no stop authority.
// Verification re-reads the records and rechecks the root pin.
type Snapshot struct {
	Locator Locator
	Names   [4]string
	Records [4][]byte
}

// Exact historical observation shares every raw record and root check with
// latest-owner selection, but a later accepted intent is not a mutation of
// these immutable records and cannot change the subject of a stop request.
func ReadSequence(ctx context.Context, reader *taskdir.ReadOnlyStore, pin taskdir.RootPin, sequence uint64) (Locator, error) {
	snapshot, err := ReadSnapshot(ctx, reader, pin, sequence)
	if err != nil {
		return Locator{}, err
	}
	if err = VerifySelected(ctx, reader, snapshot.Locator, snapshot.Names, snapshot.Records); err != nil {
		return Locator{}, err
	}
	return snapshot.Locator, nil
}

func ReadSnapshot(ctx context.Context, reader *taskdir.ReadOnlyStore, pin taskdir.RootPin, sequence uint64) (Snapshot, error) {
	if ctx == nil || reader == nil {
		return Snapshot{}, os.ErrInvalid
	}
	names := [4]string{recordpath.IntentName(sequence), recordpath.AssumptionName(sequence), recordpath.PublicationName(sequence), recordpath.SettlementName(sequence)}
	var records [4][]byte
	for index, name := range names {
		data, err := reader.ReadInfrastructureRecordContext(ctx, name)
		if index == 3 && task.RecordAbsent(err) {
			continue
		}
		if index == 3 {
			if interrupted := interruptedOptionalRead(ctx, err); interrupted != nil {
				return Snapshot{}, interrupted
			}
		}
		if err != nil {
			return Snapshot{}, recordpath.EvidenceFault(err)
		}
		if len(data) == 0 {
			return Snapshot{}, errors.Join(task.ErrEvidenceFault, infraorigin.ErrIdentity)
		}
		records[index] = data
	}
	locator, err := ownerStopProjection(pin, sequence, records)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Locator: locator, Names: names, Records: records}, nil
}

func latestOwnerStopSequence(ctx context.Context, reader *taskdir.ReadOnlyStore) (uint64, error) {
	names, err := reader.InfrastructureRecordNamesContext(ctx)
	if task.RecordAbsent(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var latest uint64
	for _, name := range names {
		if !strings.HasPrefix(name, "intent-") {
			continue
		}
		sequence, parseErr := recordpath.IntentSequence(name)
		if parseErr != nil {
			return 0, parseErr
		}
		latest = max(latest, sequence)
	}
	return latest, nil
}

func ownerStopProjection(pin taskdir.RootPin, sequence uint64, records [4][]byte) (Locator, error) {
	reference, bootID, err := decodeOwnerStopIntent(pin, sequence, records[0])
	if err != nil {
		return Locator{}, err
	}
	assumption, err := decodeOwnerStopAssumption(records[1], reference)
	if err != nil {
		return Locator{}, err
	}
	publication, err := decodeOwnerStopPublication(records[2], reference, pin, taskdigest.ComputeSHA256(records[1]))
	if err != nil {
		return Locator{}, err
	}
	locator := Locator{Pin: pin, Reference: reference, Assumption: assumption, Publication: publication, PublicationSHA256: taskdigest.ComputeSHA256(records[2]), BootID: bootID}
	if len(records[3]) != 0 {
		var reason startupsettlement.Reason
		reason, err = SettlementReason(records[3], locator)
		locator.ServingReleased = reason == startupsettlement.ServingReleased
		locator.SettledAbsent = reason == startupsettlement.AssumedAbsent
	}
	return locator, err
}

func decodeOwnerStopIntent(pin taskdir.RootPin, sequence uint64, data []byte) (infrastartup.StartupReference, string, error) {
	intent, err := decodeOwnerStopObject[stopIntentRecord](data, "sequence", "epoch", "inputs")
	if err != nil {
		return infrastartup.StartupReference{}, "", err
	}
	inputs, err := decodeOwnerStopObject[stopRootInputs](intent.Inputs, "root", "root_id", "root_device", "root_inode", "boot_id")
	if err != nil {
		return infrastartup.StartupReference{}, "", err
	}
	reference := infrastartup.StartupReference{Sequence: sequence, Epoch: intent.Epoch, IntentSHA256: taskdigest.ComputeSHA256(data)}
	if err = reference.Validate(); err != nil || intent.Sequence != sequence || inputs.Root != pin.Root() || inputs.RootID != pin.RootID() || inputs.RootDevice != pin.Device() || inputs.RootInode != pin.Inode() || bootid.Compare(inputs.BootID, inputs.BootID) != bootid.Same {
		return infrastartup.StartupReference{}, "", prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	return reference, inputs.BootID, nil
}

// A successor may still be unassumed. Its accepted intent must nevertheless
// bind this root and boot; a filename or partial record is never that proof.
func SuccessorAccepted(ctx context.Context, reader *taskdir.ReadOnlyStore, selected Locator) (bool, error) {
	latest, err := latestOwnerStopSequence(ctx, reader)
	if err != nil {
		return false, err
	}
	if latest == selected.Reference.Sequence {
		return false, nil
	}
	if latest < selected.Reference.Sequence {
		return false, infraorigin.ErrIdentity
	}
	data, err := reader.ReadInfrastructureRecordContext(ctx, recordpath.IntentName(latest))
	if err != nil {
		return false, recordpath.EvidenceFault(err)
	}
	_, bootID, err := decodeOwnerStopIntent(selected.Pin, latest, data)
	if err != nil || bootid.Compare(selected.BootID, bootID) != bootid.Same {
		return false, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	current, err := reader.ReadInfrastructureRecordContext(ctx, recordpath.IntentName(latest))
	if prooferr.ContextInterruptionOnly(err) {
		return false, err
	}
	if err != nil || !bytes.Equal(current, data) {
		return false, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	if err = rootidentity.RequirePin(ctx, reader, selected.Pin); err != nil {
		return false, err
	}
	return true, nil
}

func ownerStopReference(data []byte, expected infrastartup.StartupReference) error {
	reference, err := decodeOwnerStopObject[infrastartup.StartupReference](data, "sequence", "epoch", "intent_sha256")
	if err != nil || reference != expected {
		return prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	return nil
}

func decodeOwnerStopAssumption(data []byte, reference infrastartup.StartupReference) (infrastartup.StartupAssumption, error) {
	record, err := decodeOwnerStopObject[stopAssumptionRecord](data, "startup", "process", "uid")
	if err != nil {
		return infrastartup.StartupAssumption{}, err
	}
	process, err := decodeOwnerStopObject[infrastartup.ProcessIdentity](record.Process, "pid", "start_token")
	if err != nil {
		return infrastartup.StartupAssumption{}, err
	}
	_, processErr := process.Reference()
	if err = errors.Join(ownerStopReference(record.Startup, reference), processErr); err != nil || record.UID != os.Geteuid() {
		return infrastartup.StartupAssumption{}, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	return infrastartup.StartupAssumption{Startup: reference, Process: process, UID: record.UID}, nil
}

func decodeOwnerStopPublication(data []byte, reference infrastartup.StartupReference, pin taskdir.RootPin, assumptionDigest string) (infrastartup.OwnerPublication, error) {
	record, err := decodeOwnerStopObject[stopPublicationRecord](data, "startup", "assumption_sha256", "endpoint")
	if err != nil {
		return infrastartup.OwnerPublication{}, err
	}
	endpoint, err := decodeOwnerStopObject[infrastartup.EndpointIdentity](record.Endpoint, "path", "directory_device", "directory_inode", "socket_device", "socket_inode")
	if err != nil {
		return infrastartup.OwnerPublication{}, err
	}
	protocol, err := ownerStopRecordProtocol(record.Protocol)
	if err != nil {
		return infrastartup.OwnerPublication{}, err
	}
	if err = ownerStopReference(record.Startup, reference); err != nil || record.AssumptionSHA256 != assumptionDigest || endpoint.Path != infrastartup.OwnerEndpointPath(pin.Root(), reference.Sequence) || endpoint.DirectoryDev != pin.Device() || endpoint.DirectoryInode != pin.Inode() || endpoint.SocketInode == 0 {
		return infrastartup.OwnerPublication{}, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	return infrastartup.OwnerPublication{Protocol: protocol, Startup: reference, AssumptionSHA256: assumptionDigest, Endpoint: endpoint}, nil
}

func ownerStopRecordProtocol(data json.RawMessage) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	var protocol int
	if err := json.Unmarshal(data, &protocol); err != nil || protocol <= 0 {
		return 0, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	return protocol, nil
}

func SettlementReason(data []byte, locator Locator) (startupsettlement.Reason, error) {
	record, err := decodeOwnerStopObject[stopSettlementRecord](data, "startup", "assumption_sha256", "publication_sha256", "observed_boot_id", "settled_at", "reason")
	if err != nil {
		return "", err
	}
	if _, err = ownerStopRecordProtocol(record.Protocol); err != nil {
		return "", err
	}
	if err = ownerStopReference(record.Startup, locator.Reference); err != nil || record.AssumptionSHA256 != locator.Publication.AssumptionSHA256 || record.PublicationSHA256 != locator.PublicationSHA256 {
		return "", prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	if _, err = infraprotocol.CanonicalStartupTime(record.SettledAt); err != nil {
		return "", err
	}
	relation := bootid.Compare(locator.BootID, record.ObservedBootID)
	if record.Reason == startupsettlement.PreviousBoot && relation == bootid.Different || record.Reason == startupsettlement.AssumedAbsent && relation == bootid.Same {
		return record.Reason, nil
	}
	if record.Reason != startupsettlement.ServingReleased || relation != bootid.Same {
		return "", infraorigin.ErrIdentity
	}
	return record.Reason, nil
}

func VerifyLatest(ctx context.Context, reader *taskdir.ReadOnlyStore, locator Locator, names [4]string, records [4][]byte) error {
	if err := VerifySelected(ctx, reader, locator, names, records); err != nil {
		return err
	}
	sequence, err := latestOwnerStopSequence(ctx, reader)
	if err != nil {
		return ownerStopSnapshotReadError(err)
	}
	if sequence != locator.Reference.Sequence {
		return infraorigin.ErrIdentity
	}
	pin, err := reader.PinRootContext(ctx)
	if err != nil {
		return ownerStopSnapshotReadError(err)
	}
	if !pin.Equal(locator.Pin) {
		return infraorigin.ErrIdentity
	}
	return ctx.Err()
}

func VerifySelected(ctx context.Context, reader *taskdir.ReadOnlyStore, locator Locator, names [4]string, records [4][]byte) error {
	for index, name := range names {
		current, readErr := reader.ReadInfrastructureRecordContext(ctx, name)
		if index == 3 && len(records[index]) == 0 {
			if err := verifyLateOwnerStopSettlement(ctx, current, readErr, locator); err != nil {
				return err
			}
			continue
		}
		if readErr != nil {
			return ownerStopSnapshotReadError(readErr)
		}
		if !bytes.Equal(current, records[index]) {
			return infraorigin.ErrIdentity
		}
	}
	pin, err := reader.PinRootContext(ctx)
	if err != nil {
		return ownerStopSnapshotReadError(err)
	}
	if !pin.Equal(locator.Pin) {
		return infraorigin.ErrIdentity
	}
	return ctx.Err()
}

// verifyLateOwnerStopSettlement rechecks the optional settlement that was
// absent at capture: it may still be absent, or be the selected owner's later
// bound release or absence record.
func verifyLateOwnerStopSettlement(ctx context.Context, data []byte, readErr error, locator Locator) error {
	if task.RecordAbsent(readErr) {
		return nil
	}
	if interrupted := interruptedOptionalRead(ctx, readErr); interrupted != nil {
		return interrupted
	}
	if readErr != nil {
		return ownerStopSnapshotReadError(readErr)
	}
	return validateAddedOwnerStopSettlement(data, locator)
}

func validateAddedOwnerStopSettlement(data []byte, locator Locator) error {
	reason, err := SettlementReason(data, locator)
	if err != nil || reason != startupsettlement.ServingReleased && reason != startupsettlement.AssumedAbsent {
		return prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	return nil
}

// interruptedOptionalRead returns the caller's interruption when a read of the
// optional settlement record failed only with absence and context causes. The
// record may be absent, so that read is merely interrupted, not a fault.
// Otherwise it returns nil and the caller classifies err.
func interruptedOptionalRead(ctx context.Context, err error) error {
	interrupted := ctx.Err()
	if interrupted == nil || !prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, os.ErrNotExist) || errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded)
	}) {
		return nil
	}
	return interrupted
}

// Interrupted reads cannot prove identity change. Preserve any independently
// observed identity or concrete read fault instead of hiding it as cancellation.
func ownerStopSnapshotReadError(err error) error {
	if prooferr.DecisionIs(err, infraorigin.ErrIdentity) {
		return err
	}
	canceled := errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
	if canceled && prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) || prooferr.DecisionIs(cause, task.ErrEvidenceFault)
	}) {
		return err
	}
	return prooferr.Classify(infraorigin.ErrIdentity, err)
}
