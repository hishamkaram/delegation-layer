package relay

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

const (
	AreaName        = "gui-session"
	requestName     = "request.json"
	environmentName = "environment"
	PlistName       = "job.plist"
	claimName       = "claim.json"
	resultName      = "result.json"
	Version         = 1
	maxRecordBytes  = 64 << 10
)

var ErrInsecureArea = errors.New("GUI session request area is not private")

// Helper failure codes. Codes before establishment prove the helper started
// no owner work; the caller may then establish locally.
const (
	FailureInvalidRequest = "invalid_request"
	FailureExpired        = "expired"
	FailureBootChanged    = "boot_changed"
	FailureNotGUISession  = "not_gui_session"
	FailureEstablishment  = "establishment_failed"
)

type Request struct {
	Version int    `json:"version"`
	Root    string `json:"root"`
	RootID  string `json:"root_id"`
	UID     int    `json:"uid"`
	BootID  string `json:"boot_id"`
	// DeadlineUnixNano is the caller's absolute establishment deadline.
	DeadlineUnixNano int64                              `json:"deadline_unix_nano"`
	Context          infralaunch.LaunchContextReference `json:"context"`
	// Initial is never the zero kind on the wire: its decoder refuses a present
	// empty kind, so an omitted operation travels as its ensure-own equivalent.
	Initial infrastartup.InitialOperation `json:"initial"`
}

func (r Request) Validate() error {
	if r.Version != Version || !CleanAbsolute(r.Root) || r.UID < 0 || r.BootID == "" || r.DeadlineUnixNano <= 0 {
		return fmt.Errorf("%w: invalid GUI session request", infraorigin.ErrIdentity)
	}
	if r.Initial.Kind == "" {
		return fmt.Errorf("%w: GUI session request lacks an initial operation", infraorigin.ErrIdentity)
	}
	return errors.Join(recordid.ValidateRootID(r.RootID), r.Context.Validate(), r.Initial.Validate(r.RootID))
}

func (r Request) Deadline() time.Time { return time.Unix(0, r.DeadlineUnixNano) }

type Claim struct {
	Version    int    `json:"version"`
	BootID     string `json:"boot_id"`
	PID        int    `json:"pid"`
	StartToken string `json:"start_token"`
}

type Result struct {
	Version int                                `json:"version"`
	Owner   *infrapreparation.EstablishedOwner `json:"owner,omitempty"`
	Failure string                             `json:"failure,omitempty"`
	// Reason is the helper's closed supervisor classification of an
	// establishment failure; empty when unclassified.
	Reason infrapreparation.PreparationReason `json:"reason,omitempty"`
}

func (r Result) Validate() error {
	if r.Version != Version || (r.Owner == nil) == (r.Failure == "") {
		return fmt.Errorf("%w: invalid GUI session result", infraorigin.ErrIdentity)
	}
	if r.Owner != nil {
		if r.Reason != "" {
			return fmt.Errorf("%w: GUI session result has a reason without a failure", infraorigin.ErrIdentity)
		}
		return r.Owner.Validate()
	}
	if r.Reason != "" && (r.Failure != FailureEstablishment || r.Reason.Validate() != nil) {
		return fmt.Errorf("%w: invalid GUI session failure reason", infraorigin.ErrIdentity)
	}
	switch r.Failure {
	case FailureInvalidRequest, FailureExpired, FailureBootChanged, FailureNotGUISession, FailureEstablishment:
		return nil
	}
	return fmt.Errorf("%w: unknown GUI session failure", infraorigin.ErrIdentity)
}

// StartedNoWork reports whether a failure was decided before establishment.
func (r Result) StartedNoWork() bool {
	return r.Owner == nil && r.Failure != FailureEstablishment
}

func ValidNonce(name string) bool {
	return recordid.ValidateTaskID(name) == nil
}

func newNonce() (string, error) { return randomid.NewRandomID() }

func CleanAbsolute(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && !strings.ContainsAny(path, "\x00\n\r")
}

// OpenArea opens <stateRoot>/gui-session through a rooted handle, so no
// symbolic link inside the state root can redirect relay files.
func OpenArea(stateRoot string, create bool) (_ *os.Root, resultErr error) {
	state, err := os.OpenRoot(stateRoot)
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, state.Close()) }()
	if create {
		if err = state.Mkdir(AreaName, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}
	info, err := state.Lstat(AreaName)
	if err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 || !ok || int(stat.Uid) != os.Getuid() {
		return nil, ErrInsecureArea
	}
	return state.OpenRoot(AreaName)
}

// writeOnce publishes a complete file or nothing; an existing name wins.
func writeOnce(dir *os.Root, name string, data []byte) (resultErr error) {
	suffix, err := newNonce()
	if err != nil {
		return err
	}
	staged := "." + name + "." + suffix
	file, err := dir.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if removeErr := dir.Remove(staged); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			resultErr = errors.Join(resultErr, removeErr)
		}
	}()
	_, err = file.Write(data)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return dir.Link(staged, name)
}

func writeRecord(dir *os.Root, name string, record any) error {
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		return err
	}
	return writeOnce(dir, name, data)
}

func readBounded(dir *os.Root, name string, limit int64) (data []byte, resultErr error) {
	file, err := dir.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file", infraorigin.ErrIdentity, name)
	}
	data, err = io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: %s exceeds its size limit", infraorigin.ErrIdentity, name)
	}
	return data, nil
}

func readRecord(dir *os.Root, name string, target any) error {
	data, err := readBounded(dir, name, maxRecordBytes)
	if err != nil {
		return err
	}
	return controlrecord.DecodeStrict(data, target)
}

func ReadRequest(dir *os.Root) (Request, error) {
	var record Request
	if err := readRecord(dir, requestName, &record); err != nil {
		return Request{}, err
	}
	return record, record.Validate()
}

// ReadResult returns found false while the helper has not published a result.
func ReadResult(dir *os.Root) (Result, bool, error) {
	var record Result
	err := readRecord(dir, resultName, &record)
	if prooferr.DecisionIs(err, fs.ErrNotExist) {
		return Result{}, false, nil
	}
	if err != nil {
		return Result{}, false, err
	}
	return record, true, record.Validate()
}

func ReadClaim(dir *os.Root) (Claim, bool, error) {
	var record Claim
	err := readRecord(dir, claimName, &record)
	if prooferr.DecisionIs(err, fs.ErrNotExist) {
		return Claim{}, false, nil
	}
	if err != nil {
		return Claim{}, false, err
	}
	if record.Version != Version || record.BootID == "" || record.PID <= 0 || record.StartToken == "" {
		return Claim{}, false, fmt.Errorf("%w: invalid GUI session claim", infraorigin.ErrIdentity)
	}
	return record, true, nil
}
