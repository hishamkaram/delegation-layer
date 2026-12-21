package helper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/preflight"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/relay"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
)

type helperFacts struct {
	self    processidentity.ProcessRef
	session preflight.Facts
}

// Forwarded is the establishment a helper runs for its caller's state root.
type Forwarded struct {
	Root          string
	RootID        string
	Establishment infrastructure.ForwardedEstablishment
}

// EstablishFunc performs the ordinary outside establishment and waits for the
// owner's contact. Trusted app composition supplies it.
type EstablishFunc func(context.Context, Forwarded) (infrapreparation.EstablishedOwner, error)

// ClassifyFunc maps an establishment failure to the supervisor's closed
// failure reason, or "" when it has none. Trusted app composition supplies it.
type ClassifyFunc func(error) string

// RunHelper serves one relayed request directory. It claims the request
// first, so a caller never takes another birth path once a helper exists, and
// it always publishes a result after a successful claim.
func RunHelper(ctx context.Context, requestDir string, establish EstablishFunc, classify ClassifyFunc) error {
	return runHelper(ctx, requestDir, establish, classify, observeHelper)
}

func runHelper(ctx context.Context, requestDir string, establish EstablishFunc, classify ClassifyFunc, observe func(string) (helperFacts, error)) (resultErr error) {
	if ctx == nil || establish == nil || classify == nil || observe == nil || !relay.CleanAbsolute(requestDir) {
		return os.ErrInvalid
	}
	nonce := filepath.Base(requestDir)
	area := filepath.Dir(requestDir)
	if !relay.ValidNonce(nonce) || filepath.Base(area) != relay.AreaName {
		return fmt.Errorf("%w: not a GUI session request directory", infraorigin.ErrIdentity)
	}
	stateRoot := filepath.Dir(area)
	areaRoot, err := relay.OpenArea(stateRoot, false)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, areaRoot.Close()) }()
	dir, err := areaRoot.OpenRoot(nonce)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, dir.Close()) }()
	facts, err := observe(stateRoot)
	if err != nil {
		return err
	}
	if err = relay.WriteClaim(dir, facts.session.BootID, facts.self); err != nil {
		return err
	}
	published, cause := serveClaimed(ctx, dir, facts, establish)
	if published.Failure == relay.FailureEstablishment {
		published.Reason = classifiedReason(classify(cause))
	}
	// A request stopped before establishment still holds the caller's
	// environment; no claimed helper leaves it behind.
	return errors.Join(cause, relay.DiscardEnvironment(dir), relay.WriteResult(dir, published))
}

// classifiedReason keeps only the closed reasons the result may carry.
func classifiedReason(reason string) infrapreparation.PreparationReason {
	if classified := infrapreparation.PreparationReason(reason); classified.Validate() == nil {
		return classified
	}
	return ""
}

func observeHelper(stateRoot string) (helperFacts, error) {
	self, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		return helperFacts{}, err
	}
	bootID, err := bootid.Current()
	if err != nil {
		return helperFacts{}, err
	}
	return helperFacts{self: self, session: preflight.Facts{StateRoot: stateRoot, UID: os.Getuid(), BootID: bootID, Now: time.Now(), Session: macsession.Current().Status()}}, nil
}

func serveClaimed(ctx context.Context, dir *os.Root, facts helperFacts, establish EstablishFunc) (relay.Result, error) {
	record, err := relay.ReadRequest(dir)
	if err != nil {
		return relay.Result{Version: relay.Version, Failure: relay.FailureInvalidRequest}, err
	}
	if code := preflight.Refusal(record, facts.session); code != "" {
		return relay.Result{Version: relay.Version, Failure: code}, nil
	}
	environment, err := relay.TakeEnvironment(dir)
	if err != nil {
		return relay.Result{Version: relay.Version, Failure: relay.FailureInvalidRequest}, err
	}
	ctx, cancel := context.WithDeadline(ctx, record.Deadline())
	defer cancel()
	owner, err := establish(ctx, Forwarded{Root: record.Root, RootID: record.RootID, Establishment: infrastructure.ForwardedEstablishment{
		Context: record.Context, Initial: record.Initial, Deadline: record.Deadline(), Environment: environment,
	}})
	if err == nil {
		err = owner.Validate()
	}
	if err != nil {
		return relay.Result{Version: relay.Version, Failure: relay.FailureEstablishment}, err
	}
	return relay.Result{Version: relay.Version, Owner: &owner}, nil
}
