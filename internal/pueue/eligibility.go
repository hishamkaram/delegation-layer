package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// PrivateSupervisorDirectoryAbsent is narrower than bootstrap eligibility:
// even an empty/schema-only private directory is present. This passive App
// guard never provisions a lock, repairs state or infers resident absence.
func PrivateSupervisorDirectoryAbsent(ctx context.Context, root taskdir.RootPin) (absent bool, resultErr error) {
	if err := controlpin.Check(ctx, root); err != nil {
		return false, err
	}
	path := filepath.Join(root.Root(), privatepath.SupervisorDirectory)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return true, controlpin.Check(ctx, root)
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false, protocol.ErrBinding
	}
	directory, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	held, err := directory.Stat()
	if err != nil || !os.SameFile(info, held) {
		return false, prooferr.Classify(protocol.ErrBinding, err)
	}
	return false, controlpin.Check(ctx, root)
}

// PrivateSupervisorInitialBootstrapEligible reports only the absence of any
// predecessor authority. A schema-only ordinary bootstrap intent may resume.
// The existing journal owners retain all mutation and launch authority. A
// stable decision requires the caller's existing generation SH or bootstrap EX;
// this observation neither provisions state nor creates a lease.
func PrivateSupervisorInitialBootstrapEligible(stateRoot string) (bool, error) {
	facts, err := generationfacts.Load(stateRoot)
	if err != nil {
		return false, err
	}
	bootstrap, _, bootstrapErr := bootstraprecord.Read(stateRoot)
	_, publishing, publicationErr := identityrecord.ReadPublication(stateRoot)
	_, historyFound, historyErr := migrationhistory.Read(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
	recoveryPublicationErr := readInitialBootstrapRecoveryPublication(stateRoot)
	if err = errors.Join(facts.PublishedErr, facts.IdentityErr, facts.MigrationErr, facts.AliasErr,
		facts.AliasPublicationErr, facts.TransitionErr, facts.IdentityPublicationReadErr,
		bootstrapErr, publicationErr, historyErr, recoveryPublicationErr); err != nil {
		return false, err
	}
	return facts.InitialBootstrapEligible(bootstrap, publishing, historyFound), nil
}

// The general generation observer detects staged artifacts without decoding
// them. This initial-bootstrap decision also preserves malformed intent errors.
func readInitialBootstrapRecoveryPublication(stateRoot string) error {
	data, err := recordfile.Read(recoverybinding.PendingRecordPath(stateRoot), protocol.MaxControlBytes)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	_, err = recoverybinding.DecodePublication(stateRoot, data)
	return err
}
