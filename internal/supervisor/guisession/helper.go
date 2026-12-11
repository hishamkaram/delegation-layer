package guisession

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
)

// Forwarded is the establishment a helper runs for its caller's state root.
type Forwarded struct {
	Root          string
	RootID        string
	Establishment infrastructure.ForwardedEstablishment
}

// EstablishFunc performs the ordinary outside establishment and waits for the
// owner's contact. Trusted app composition supplies it.
type EstablishFunc func(context.Context, Forwarded) (infrastructure.EstablishedOwner, error)

// ClassifyFunc maps an establishment failure to the supervisor's closed
// failure reason, or "" when it has none. Trusted app composition supplies it.
type ClassifyFunc func(error) string

// helperFacts are the helper's own observations, checked against the request.
type helperFacts struct {
	self      lifetime.ProcessRef
	stateRoot string
	uid       int
	bootID    string
	now       time.Time
	session   macsession.Status
}

// preflight returns the failure code that stops a helper before any owner
// work, or "" when the request may be established in this session.
func preflight(record request, facts helperFacts) string {
	switch {
	case record.Root != facts.stateRoot || record.UID != facts.uid:
		return failureInvalidRequest
	case lifetime.CompareBootIDs(record.BootID, facts.bootID) != lifetime.BootSame:
		return failureBootChanged
	case !facts.now.Before(record.deadline()):
		return failureExpired
	case facts.session != macsession.StatusGUI:
		return failureNotGUISession
	}
	return ""
}

// RunHelper serves one relayed request directory. It claims the request
// first, so a caller never takes another birth path once a helper exists, and
// it always publishes a result after a successful claim.
func RunHelper(ctx context.Context, requestDir string, establish EstablishFunc, classify ClassifyFunc) error {
	return runHelper(ctx, requestDir, establish, classify, observeHelper)
}

func runHelper(ctx context.Context, requestDir string, establish EstablishFunc, classify ClassifyFunc, observe func(string) (helperFacts, error)) (resultErr error) {
	if ctx == nil || establish == nil || classify == nil || observe == nil || !cleanAbsolute(requestDir) {
		return os.ErrInvalid
	}
	nonce := filepath.Base(requestDir)
	area := filepath.Dir(requestDir)
	if !validNonce(nonce) || filepath.Base(area) != areaName {
		return fmt.Errorf("%w: not a GUI session request directory", infrastructure.ErrIdentity)
	}
	stateRoot := filepath.Dir(area)
	relay, err := openArea(stateRoot, false)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, relay.Close()) }()
	dir, err := relay.OpenRoot(nonce)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, dir.Close()) }()
	facts, err := observe(stateRoot)
	if err != nil {
		return err
	}
	if err = claimRequest(dir, facts); err != nil {
		return err
	}
	published, cause := serveClaimed(ctx, dir, facts, establish)
	if published.Failure == failureEstablishment {
		published.Reason = classifiedReason(classify(cause))
	}
	// A request stopped before establishment still holds the caller's
	// environment; no claimed helper leaves it behind.
	return errors.Join(cause, discardEnvironment(dir), writeRecord(dir, resultName, published))
}

// classifiedReason keeps only the closed reasons the result may carry.
func classifiedReason(reason string) infrastructure.PreparationReason {
	if classified := infrastructure.PreparationReason(reason); classified.Validate() == nil {
		return classified
	}
	return ""
}

func discardEnvironment(dir *os.Root) error {
	if err := dir.Remove(environmentName); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func observeHelper(stateRoot string) (helperFacts, error) {
	self, err := lifetime.ObserveProcess(os.Getpid())
	if err != nil {
		return helperFacts{}, err
	}
	bootID, err := lifetime.BootID()
	if err != nil {
		return helperFacts{}, err
	}
	return helperFacts{self: self, stateRoot: stateRoot, uid: os.Getuid(), bootID: bootID, now: time.Now(), session: macsession.Current().Status()}, nil
}

func claimRequest(dir *os.Root, facts helperFacts) error {
	return writeRecord(dir, claimName, claim{Version: wireVersion, BootID: facts.bootID, PID: facts.self.PID(), StartToken: facts.self.StartToken()})
}

func serveClaimed(ctx context.Context, dir *os.Root, facts helperFacts, establish EstablishFunc) (result, error) {
	record, err := readRequest(dir)
	if err != nil {
		return result{Version: wireVersion, Failure: failureInvalidRequest}, err
	}
	if code := preflight(record, facts); code != "" {
		return result{Version: wireVersion, Failure: code}, nil
	}
	environment, err := takeEnvironment(dir)
	if err != nil {
		return result{Version: wireVersion, Failure: failureInvalidRequest}, err
	}
	ctx, cancel := context.WithDeadline(ctx, record.deadline())
	defer cancel()
	owner, err := establish(ctx, Forwarded{Root: record.Root, RootID: record.RootID, Establishment: infrastructure.ForwardedEstablishment{
		Context: record.Context, Initial: record.Initial, Deadline: record.deadline(), Environment: environment,
	}})
	if err == nil {
		err = owner.Validate()
	}
	if err != nil {
		return result{Version: wireVersion, Failure: failureEstablishment}, err
	}
	return result{Version: wireVersion, Owner: &owner}, nil
}

// takeEnvironment reads the caller's raw environment and removes it, so
// inherited values exist on disk only until the helper starts.
func takeEnvironment(dir *os.Root) ([]string, error) {
	data, err := readBounded(dir, environmentName, maxEnvironmentBytes)
	if err != nil {
		return nil, err
	}
	if err = dir.Remove(environmentName); err != nil {
		return nil, err
	}
	return decodeEnvironment(data)
}
