//go:build darwin

package darwinproc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"unsafe"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"golang.org/x/sys/unix"
)

const (
	pidInfo             int32  = 2
	uniqueIDFlavor      uint32 = 17
	uniqueIDSize               = 56
	observationAttempts        = 3
)

// Reader uses the guardian-owned libSystem binding for identity reads.
type Reader func(callNum int32, pid int32, flavor uint32, arg uint64, buffer []byte) (int, error)

type kinfoLookup func(pid int) (*unix.KinfoProc, error)

type Identity struct {
	StartToken string
	UniqueID   uint64
	PIDVersion int32
	Zombie     bool
}

func (r Reader) Started(pid int) (bool, Identity, error) {
	return observe(pid, r.startedInfo, Kinfo)
}

func (r Reader) startedInfo(callNum int32, pid int32, flavor uint32, arg uint64, buffer []byte) (int, error) {
	if callNum == pidInfo && flavor == uniqueIDFlavor {
		// Only a successfully started, unreaped child may include zombie
		// identity. Live observation and signal authority keep their arg 0.
		arg = 1
	}
	return r(callNum, pid, flavor, arg, buffer)
}

func (r Reader) Inspect(pid int) (bool, bool, string, error) {
	present, identity, err := r.Info(pid)
	if err != nil || !present {
		return present, false, "", err
	}
	return true, identity.Zombie, identity.StartToken, nil
}

func (r Reader) Info(pid int) (bool, Identity, error) {
	return observe(pid, r, Kinfo)
}

// Kinfo returns a kernel snapshot for inspection. It grants no signal authority.
func Kinfo(pid int) (*unix.KinfoProc, error) {
	raw, err := unix.SysctlRaw("kern.proc.pid", pid)
	if err != nil {
		return nil, err
	}
	return decodeKinfo(raw)
}

func decodeKinfo(raw []byte) (*unix.KinfoProc, error) {
	if len(raw) == 0 {
		// kern.proc.pid reports a successful zero-byte result when the PID
		// exits during or before the read. SysctlKinfoProc turns this into
		// EIO, losing the distinction between absence and an ABI mismatch.
		return nil, nil
	}
	if len(raw) != unix.SizeofKinfoProc {
		return nil, fmt.Errorf(
			"%w: Darwin kinfo response size %d, want %d",
			scopeerr.ErrUnverifiableLaunch,
			len(raw),
			unix.SizeofKinfoProc,
		)
	}
	var process unix.KinfoProc
	copy(unsafe.Slice((*byte)(unsafe.Pointer(&process)), unix.SizeofKinfoProc), raw)
	return &process, nil
}

func observe(
	pid int,
	procInfo Reader,
	lookup kinfoLookup,
) (bool, Identity, error) {
	if pid <= 0 {
		return false, Identity{}, fmt.Errorf("%w: invalid PID %d", scopeerr.ErrInvalidLaunchRef, pid)
	}
	if procInfo == nil || lookup == nil {
		return false, Identity{}, fmt.Errorf("%w: Darwin process identity ABI is unavailable", scopeerr.ErrUnverifiableLaunch)
	}
	var transitionErr error
	for attempt := 0; attempt < observationAttempts; attempt++ {
		present, identity, retry, err := observeOnce(pid, procInfo, lookup)
		if !retry {
			return present, identity, err
		}
		transitionErr = err
	}
	return false, Identity{}, transitionErr
}

func observeOnce(
	pid int,
	procInfo Reader,
	lookup kinfoLookup,
) (bool, Identity, bool, error) {
	process, err := lookup(pid)
	if err != nil {
		return classifyLookupError(pid, err)
	}
	if process == nil {
		return false, Identity{}, false, nil
	}
	if process.Proc.P_pid != int32(pid) {
		return false, Identity{}, false, errors.New("darwin process identity is ambiguous")
	}
	identity, err := fromKinfo(pid, *process, procInfo)
	if err != nil {
		return classifyInfoError(pid, err)
	}
	return true, identity, false, nil
}

func classifyLookupError(pid int, err error) (bool, Identity, bool, error) {
	if errors.Is(err, unix.ESRCH) {
		return false, Identity{}, false, nil
	}
	resultErr := fmt.Errorf("inspect PID %d: %w", pid, err)
	return false, Identity{}, errors.Is(err, unix.EIO), resultErr
}

func classifyInfoError(pid int, err error) (bool, Identity, bool, error) {
	if errors.Is(err, unix.ESRCH) {
		return false, Identity{}, false, nil
	}
	if errors.Is(err, unix.EIO) {
		return false, Identity{}, true, fmt.Errorf("inspect PID %d identity: %w", pid, err)
	}
	return false, Identity{}, false, err
}

func fromKinfo(pid int, process unix.KinfoProc, procInfo Reader) (Identity, error) {
	if process.Proc.P_pid != int32(pid) {
		return Identity{}, errors.New("darwin process identity PID does not match lookup")
	}
	start := process.Proc.P_starttime
	if start.Sec <= 0 || start.Usec < 0 || start.Usec >= 1_000_000 {
		return Identity{}, fmt.Errorf("%w: invalid Darwin start identity for PID %d", scopeerr.ErrUnverifiableLaunch, pid)
	}
	uniqueID, pidVersion, err := readUniqueIdentifier(pid, procInfo)
	if err != nil {
		return Identity{}, err
	}
	return Identity{
		StartToken: incarnation.DarwinLaunch(start, uniqueID),
		UniqueID:   uniqueID,
		PIDVersion: pidVersion,
		Zombie:     process.Proc.P_stat == 5,
	}, nil
}

func readUniqueIdentifier(pid int, procInfo Reader) (uint64, int32, error) {
	if pid <= 0 {
		return 0, 0, fmt.Errorf("%w: invalid Darwin process PID %d", scopeerr.ErrInvalidLaunchRef, pid)
	}
	if procInfo == nil {
		return 0, 0, fmt.Errorf("%w: Darwin proc_info identity call is unavailable", scopeerr.ErrUnverifiableLaunch)
	}
	response := make([]byte, uniqueIDSize)
	returned, err := procInfo(
		pidInfo,
		int32(pid),
		uniqueIDFlavor,
		0,
		response,
	)
	if err != nil {
		return 0, 0, err
	}
	if returned != uniqueIDSize || len(response) != uniqueIDSize {
		return 0, 0, fmt.Errorf(
			"%w: Darwin unique-identifier response size %d, want %d",
			scopeerr.ErrUnverifiableLaunch,
			returned,
			uniqueIDSize,
		)
	}
	uniqueID := binary.LittleEndian.Uint64(response[16:24])
	if uniqueID == 0 {
		return 0, 0, fmt.Errorf("%w: Darwin PID %d has no unique process identity", scopeerr.ErrUnverifiableLaunch, pid)
	}
	pidVersion := int32(binary.LittleEndian.Uint32(response[32:36]))
	if pidVersion < 0 {
		return 0, 0, fmt.Errorf("%w: Darwin PID %d has invalid pidversion %d", scopeerr.ErrUnverifiableLaunch, pid, pidVersion)
	}
	return uniqueID, pidVersion, nil
}

func (r Reader) Capability() error {
	present, identity, err := r.Info(os.Getpid())
	if err != nil {
		return fmt.Errorf("%w: Darwin proc_info identity capability: %w", scopeerr.ErrUnverifiableLaunch, err)
	}
	if !present || identity.UniqueID == 0 {
		return fmt.Errorf("%w: Darwin proc_info identity capability returned no current process", scopeerr.ErrUnverifiableLaunch)
	}
	return nil
}

func (r Reader) Census(pid int, process unix.KinfoProc) (bool, Identity, error) {
	identity, err := fromKinfo(pid, process, r)
	if err == nil {
		return true, identity, nil
	}
	if errors.Is(err, unix.ESRCH) {
		return false, Identity{}, nil
	}
	if !errors.Is(err, unix.EIO) {
		return false, Identity{}, err
	}

	// The all-process table can outlive one entry long enough for its exact
	// proc_info read to race with exit. Reobserve the exact PID and accept the
	// refreshed identity only if it still matches the table entry's checked
	// start timestamp. A reused PID is deferred to the next complete census.
	present, refreshed, refreshErr := r.Info(pid)
	if refreshErr != nil || !present {
		return false, Identity{}, refreshErr
	}
	if !incarnation.Matches(refreshed.StartToken, incarnation.DarwinTimestamp(process.Proc.P_starttime)) {
		return false, Identity{}, nil
	}
	return true, refreshed, nil
}

func StartedGroup(pid int, groupID func(int) (int, error)) (int, error) {
	return startedGroupWith(pid, groupID, Kinfo)
}

func startedGroupWith(pid int, groupID func(int) (int, error), lookup kinfoLookup) (int, error) {
	pgid, err := groupID(pid)
	if !errors.Is(err, unix.ESRCH) {
		return pgid, err
	}
	// Getpgid excludes exited processes. The caller still owns this child's
	// single Wait, so its PID and kinfo group cannot belong to a reused PID.
	process, err := lookup(pid)
	if err != nil {
		return 0, err
	}
	if process == nil || int(process.Proc.P_pid) != pid || process.Eproc.Pgid <= 1 {
		return 0, fmt.Errorf("%w: started process-group kinfo is absent or invalid", scopeerr.ErrUnverifiableLaunch)
	}
	return int(process.Eproc.Pgid), nil
}
