package rootbinding

import (
	"fmt"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrootbinding "github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
)

// Pin describes a physical observation. Reconciliation never acquires a lock
// or grants permission to replace a root record.
type Pin interface {
	Root() string
	RootID() string
	Device() uint64
	Inode() uint64
}

// Reconciliation contains only digests of token and history evidence.
type Reconciliation struct {
	RootID   string                                 `json:"root_id"`
	Origin   taskrootbinding.RootContextCoordinates `json:"origin"`
	Accepted taskrootbinding.RootContextCoordinates `json:"accepted"`
	// Internal challenge input. This is also a Gateway wire guard, not telemetry.
	TokenSHA256        string `json:"-"`
	RootRecordSHA256   string `json:"root_record_sha256"`
	HistorySHA256      string `json:"history_sha256"`
	Challenge          string `json:"challenge"`
	AlreadyReconciled  bool   `json:"already_reconciled"`
	TaskRequests       int    `json:"task_requests"`
	InspectionRequests int    `json:"inspection_requests"`
}

func Coordinates(pin Pin) taskrootbinding.RootContextCoordinates {
	return taskrootbinding.RootContextCoordinates{Device: pin.Device(), Inode: pin.Inode()}
}

func Decode(data []byte) (*rootrecord.RootRecord, error) {
	var record rootrecord.RootRecord
	if err := controlrecord.DecodeStrict(data, &record); err != nil {
		return nil, err
	}
	if err := rootrecord.ValidateRootRecord(&record); err != nil {
		return nil, err
	}
	return &record, nil
}

func ValidatePreimage(pin Pin, record *rootrecord.RootRecord, expectedToken string, origin taskrootbinding.RootContextCoordinates) error {
	if err := taskdigest.ValidateSHA256(expectedToken); err != nil {
		return err
	}
	token, err := taskrootbinding.ConnectorRootToken(pin.RootID(), origin)
	if err != nil {
		return err
	}
	if token != expectedToken || origin.Inode != pin.Inode() {
		return fmt.Errorf("%w: expected token does not identify the proposed origin and current inode", taskfault.ErrIdentityMismatch)
	}
	if binding := record.ContextBinding; binding != nil && (binding.Root != pin.Root() || binding.Origin != origin) {
		return fmt.Errorf("%w: root context origin and canonical path are immutable", taskfault.ErrIdentityMismatch)
	}
	return nil
}

func challenge(pin Pin, result Reconciliation) (string, error) {
	return recordcodec.Digest(struct {
		Domain           string                                 `json:"domain"`
		Root             string                                 `json:"root"`
		RootID           string                                 `json:"root_id"`
		Origin           taskrootbinding.RootContextCoordinates `json:"origin"`
		Accepted         taskrootbinding.RootContextCoordinates `json:"accepted"`
		TokenSHA256      string                                 `json:"token_sha256"`
		RootRecordSHA256 string                                 `json:"root_record_sha256"`
		HistorySHA256    string                                 `json:"history_sha256"`
	}{"delegate-root-context-reconciliation-v1", pin.Root(), pin.RootID(), result.Origin, result.Accepted, result.TokenSHA256, result.RootRecordSHA256, result.HistorySHA256})
}

func Prepare(pin Pin, origin taskrootbinding.RootContextCoordinates, expectedToken string, data []byte) Reconciliation {
	return Reconciliation{
		RootID: pin.RootID(), Origin: origin, Accepted: Coordinates(pin),
		TokenSHA256: taskdigest.ComputeSHA256([]byte(expectedToken)), RootRecordSHA256: taskdigest.ComputeSHA256(data),
	}
}

func (result *Reconciliation) BindHistory(pin Pin, record *rootrecord.RootRecord) error {
	var err error
	result.Challenge, err = challenge(pin, *result)
	if err != nil {
		return err
	}
	if binding := record.ContextBinding; binding != nil && binding.Accepted == result.Accepted {
		result.AlreadyReconciled, result.Challenge = true, binding.Challenge
	}
	return nil
}

func (r Reconciliation) Replacement(pin Pin, original *rootrecord.RootRecord, now func() time.Time) ([]byte, error) {
	record := *original
	record.RequiredFeatures = slices.Clone(record.RequiredFeatures)
	if !slices.Contains(record.RequiredFeatures, taskrootbinding.RootContextBindingFeature) {
		record.RequiredFeatures = append(record.RequiredFeatures, taskrootbinding.RootContextBindingFeature)
	}
	record.ContextBinding = &taskrootbinding.RootContextBinding{
		Version: 1, Root: pin.Root(), Origin: r.Origin,
		Accepted: r.Accepted, Challenge: r.Challenge,
		ConfirmedAt: now().UTC().Format(time.RFC3339Nano),
	}
	if err := rootrecord.ValidateRootRecord(&record); err != nil {
		return nil, err
	}
	data, err := recordcodec.MarshalControl(record)
	if err != nil {
		return nil, err
	}
	return data, nil
}
