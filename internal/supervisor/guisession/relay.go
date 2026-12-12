// Package guisession starts a private runtime owner inside the user's macOS
// GUI login session when the outside caller runs in another security session,
// for example over SSH. Processes inherit their security session, and
// Keychain-backed providers can authenticate only from the GUI session.
//
// The caller relays its exact establishment request through a private request
// directory to a one-shot launchd job in the gui/<uid> domain. The job runs
// delegate-run as a helper that performs the ordinary outside establishment;
// the owner's election makes the helper equivalent to a concurrent local
// caller. This package owns the request directories under <root>/gui-session:
// the caller writes request, environment and job files; the helper writes the
// create-once claim and result; the caller's reaper removes finished requests.
package guisession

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

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
)

const (
	areaName        = "gui-session"
	requestName     = "request.json"
	environmentName = "environment"
	plistName       = "job.plist"
	claimName       = "claim.json"
	resultName      = "result.json"
	wireVersion     = 1
	labelPrefix     = "delegate.gui-session."
	// HelperMode is the delegate-run argument that runs the session helper.
	HelperMode = "--gui-session-helper"

	maxRecordBytes      = 64 << 10
	maxEnvironmentBytes = 4 << 20
	// orphanAge bounds how long a request directory without a readable request
	// is treated as a concurrent caller's write in progress.
	orphanAge = 10 * time.Minute
)

// Helper failure codes. Codes before establishment prove the helper started
// no owner work; the caller may then establish locally.
const (
	failureInvalidRequest = "invalid_request"
	failureExpired        = "expired"
	failureBootChanged    = "boot_changed"
	failureNotGUISession  = "not_gui_session"
	failureEstablishment  = "establishment_failed"
)

var (
	// ErrUnavailable means no helper ran owner work for this request, so the
	// caller can establish in its own session. It never means GUI is absent.
	ErrUnavailable = errors.New("macOS GUI login session establishment unavailable")
	// ErrUnresolved means a helper may have run owner work. The caller must not
	// start a second birth path; a later attempt joins the same election.
	ErrUnresolved = errors.New("macOS GUI login session establishment did not complete")

	errInsecureArea = errors.New("GUI session request area is not private")
)

type request struct {
	Version int    `json:"version"`
	Root    string `json:"root"`
	RootID  string `json:"root_id"`
	UID     int    `json:"uid"`
	BootID  string `json:"boot_id"`
	// DeadlineUnixNano is the caller's absolute establishment deadline.
	DeadlineUnixNano int64                                 `json:"deadline_unix_nano"`
	Context          infrastructure.LaunchContextReference `json:"context"`
	// Initial is never the zero kind on the wire: its decoder refuses a present
	// empty kind, so an omitted operation travels as its ensure-own equivalent.
	Initial infrastructure.InitialOperation `json:"initial"`
}

func (r request) validate() error {
	if r.Version != wireVersion || !cleanAbsolute(r.Root) || r.UID < 0 || r.BootID == "" || r.DeadlineUnixNano <= 0 {
		return fmt.Errorf("%w: invalid GUI session request", infrastructure.ErrIdentity)
	}
	if r.Initial.Kind == "" {
		return fmt.Errorf("%w: GUI session request lacks an initial operation", infrastructure.ErrIdentity)
	}
	return errors.Join(task.ValidateRootID(r.RootID), r.Context.Validate(), r.Initial.Validate(r.RootID))
}

func (r request) deadline() time.Time { return time.Unix(0, r.DeadlineUnixNano) }

type claim struct {
	Version    int    `json:"version"`
	BootID     string `json:"boot_id"`
	PID        int    `json:"pid"`
	StartToken string `json:"start_token"`
}

type result struct {
	Version int                              `json:"version"`
	Owner   *infrastructure.EstablishedOwner `json:"owner,omitempty"`
	Failure string                           `json:"failure,omitempty"`
	// Reason is the helper's closed supervisor classification of an
	// establishment failure; empty when unclassified.
	Reason infrastructure.PreparationReason `json:"reason,omitempty"`
}

// EstablishmentFailedError is a helper's establishment failure. It remains
// unresolved, since the helper's attempt may have started an owner, and
// carries the helper's classified reason for the caller's public failure.
type EstablishmentFailedError struct {
	Reason infrastructure.PreparationReason
}

func (e *EstablishmentFailedError) Error() string {
	if e.Reason == "" {
		return "GUI session helper establishment failed"
	}
	return "GUI session helper establishment failed: " + string(e.Reason)
}

func (e *EstablishmentFailedError) Unwrap() error { return ErrUnresolved }

func (r result) validate() error {
	if r.Version != wireVersion || (r.Owner == nil) == (r.Failure == "") {
		return fmt.Errorf("%w: invalid GUI session result", infrastructure.ErrIdentity)
	}
	if r.Owner != nil {
		if r.Reason != "" {
			return fmt.Errorf("%w: GUI session result has a reason without a failure", infrastructure.ErrIdentity)
		}
		return r.Owner.Validate()
	}
	if r.Reason != "" && (r.Failure != failureEstablishment || r.Reason.Validate() != nil) {
		return fmt.Errorf("%w: invalid GUI session failure reason", infrastructure.ErrIdentity)
	}
	switch r.Failure {
	case failureInvalidRequest, failureExpired, failureBootChanged, failureNotGUISession, failureEstablishment:
		return nil
	}
	return fmt.Errorf("%w: unknown GUI session failure", infrastructure.ErrIdentity)
}

// startedNoWork reports whether a failure was decided before establishment.
func (r result) startedNoWork() bool {
	return r.Owner == nil && r.Failure != failureEstablishment
}

func label(nonce string) string { return labelPrefix + nonce }

func validNonce(name string) bool {
	return task.ValidateTaskID(name) == nil
}

func newNonce() (string, error) { return randomid.NewRandomID() }

func cleanAbsolute(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && !strings.ContainsAny(path, "\x00\n\r")
}

// openArea opens <stateRoot>/gui-session through a rooted handle, so no
// symbolic link inside the state root can redirect relay files.
func openArea(stateRoot string, create bool) (_ *os.Root, resultErr error) {
	state, err := os.OpenRoot(stateRoot)
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, state.Close()) }()
	if create {
		if err = state.Mkdir(areaName, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}
	info, err := state.Lstat(areaName)
	if err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 || !ok || int(stat.Uid) != os.Getuid() {
		return nil, errInsecureArea
	}
	return state.OpenRoot(areaName)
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
	data, err := task.MarshalCanonical(record)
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
		return nil, fmt.Errorf("%w: %s is not a regular file", infrastructure.ErrIdentity, name)
	}
	data, err = io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: %s exceeds its size limit", infrastructure.ErrIdentity, name)
	}
	return data, nil
}

func readRecord(dir *os.Root, name string, target any) error {
	data, err := readBounded(dir, name, maxRecordBytes)
	if err != nil {
		return err
	}
	return task.DecodeStrict(data, target)
}

func readRequest(dir *os.Root) (request, error) {
	var record request
	if err := readRecord(dir, requestName, &record); err != nil {
		return request{}, err
	}
	return record, record.validate()
}

// readResult returns found false while the helper has not published a result.
func readResult(dir *os.Root) (result, bool, error) {
	var record result
	err := readRecord(dir, resultName, &record)
	if errors.Is(err, fs.ErrNotExist) {
		return result{}, false, nil
	}
	if err != nil {
		return result{}, false, err
	}
	return record, true, record.validate()
}

func readClaim(dir *os.Root) (claim, bool, error) {
	var record claim
	err := readRecord(dir, claimName, &record)
	if errors.Is(err, fs.ErrNotExist) {
		return claim{}, false, nil
	}
	if err != nil {
		return claim{}, false, err
	}
	if record.Version != wireVersion || record.BootID == "" || record.PID <= 0 || record.StartToken == "" {
		return claim{}, false, fmt.Errorf("%w: invalid GUI session claim", infrastructure.ErrIdentity)
	}
	return record, true, nil
}

// encodeEnvironment preserves each entry's exact bytes, including non-UTF-8
// values, as NUL-terminated entries. Native environment entries hold no NUL.
func encodeEnvironment(environment []string) ([]byte, error) {
	var b strings.Builder
	for _, entry := range environment {
		if strings.ContainsRune(entry, 0) {
			return nil, fmt.Errorf("%w: environment entry contains NUL", infrastructure.ErrIdentity)
		}
		b.WriteString(entry)
		b.WriteByte(0)
	}
	if b.Len() > maxEnvironmentBytes {
		return nil, fmt.Errorf("%w: environment exceeds its size limit", infrastructure.ErrIdentity)
	}
	return []byte(b.String()), nil
}

func decodeEnvironment(data []byte) ([]string, error) {
	if len(data) == 0 {
		return []string{}, nil
	}
	if data[len(data)-1] != 0 {
		return nil, fmt.Errorf("%w: truncated environment", infrastructure.ErrIdentity)
	}
	return strings.Split(string(data[:len(data)-1]), "\x00"), nil
}
