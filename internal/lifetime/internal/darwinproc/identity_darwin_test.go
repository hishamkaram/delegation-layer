//go:build darwin

package darwinproc

import (
	"encoding/binary"
	"errors"
	"strconv"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"golang.org/x/sys/unix"
)

func TestDarwinProcessInfoRejectsMalformedUniqueIdentifierResponse(t *testing.T) {
	for _, returned := range []int{uniqueIDSize - 1, uniqueIDSize + 1} {
		t.Run(strconv.Itoa(returned), func(t *testing.T) {
			_, _, err := readUniqueIdentifier(42, func(callNum int32, pid int32, flavor uint32, arg uint64, buffer []byte) (int, error) {
				if callNum != pidInfo || pid != 42 || flavor != uniqueIDFlavor || arg != 0 {
					t.Fatalf("proc_info identity call = (%d, %d, %d, %d)", callNum, pid, flavor, arg)
				}
				copy(buffer, darwinUniqueIdentifierFixture(7, 11))
				return returned, nil
			})
			if !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
				t.Fatalf("malformed identity response error = %v, want scopeerr.ErrUnverifiableLaunch", err)
			}
		})
	}
}

func TestDarwinProcessInfoRejectsNegativePIDVersion(t *testing.T) {
	_, _, err := readUniqueIdentifier(42, func(_ int32, _ int32, _ uint32, _ uint64, buffer []byte) (int, error) {
		copy(buffer, darwinUniqueIdentifierFixture(7, -1))
		return uniqueIDSize, nil
	})
	if !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("negative pidversion error = %v, want scopeerr.ErrUnverifiableLaunch", err)
	}
}

func TestDarwinKinfoDecodeDistinguishesExitFromABIMismatch(t *testing.T) {
	process, err := decodeKinfo(nil)
	if err != nil || process != nil {
		t.Fatalf("zero-byte exited kinfo result = (%#v, %v), want nil/nil", process, err)
	}

	process, err = decodeKinfo(make([]byte, unix.SizeofKinfoProc-1))
	if process != nil || !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("short nonzero kinfo result = (%#v, %v), want nil/scopeerr.ErrUnverifiableLaunch", process, err)
	}
}

func TestDarwinStartedProcessGroupIDUsesOnlyESRCHFallback(t *testing.T) {
	for _, test := range []struct {
		name  string
		group int
		err   error
	}{
		{"live", 42, nil},
		{"permission", 0, unix.EPERM},
		{"io", 0, unix.EIO},
	} {
		t.Run(test.name, func(t *testing.T) {
			group, err := startedGroupWith(42, func(pid int) (int, error) {
				if pid != 42 {
					t.Fatal("group lookup changed the started PID")
				}
				return test.group, test.err
			}, func(int) (*unix.KinfoProc, error) {
				t.Fatal("non-ESRCH group observation used kinfo fallback")
				return nil, nil
			})
			if group != test.group || !errors.Is(err, test.err) {
				t.Fatalf("group=%d error=%v, want %d/%v", group, err, test.group, test.err)
			}
		})
	}
}

func TestDarwinStartedProcessGroupIDValidatesFallbackRecord(t *testing.T) {
	for _, test := range []struct {
		name    string
		process *unix.KinfoProc
		err     error
		want    int
		wantErr error
	}{
		{"exiting", darwinStartedGroupFixture(42, 42), nil, 42, nil},
		{"absent", nil, nil, 0, scopeerr.ErrUnverifiableLaunch},
		{"different PID", darwinStartedGroupFixture(43, 42), nil, 0, scopeerr.ErrUnverifiableLaunch},
		{"zero group", darwinStartedGroupFixture(42, 0), nil, 0, scopeerr.ErrUnverifiableLaunch},
		{"init group", darwinStartedGroupFixture(42, 1), nil, 0, scopeerr.ErrUnverifiableLaunch},
		{"lookup failure", nil, unix.EPERM, 0, unix.EPERM},
	} {
		t.Run(test.name, func(t *testing.T) {
			group, err := startedGroupWith(42,
				func(int) (int, error) { return 0, unix.ESRCH },
				func(pid int) (*unix.KinfoProc, error) {
					if pid != 42 {
						t.Fatal("fallback changed the started PID")
					}
					return test.process, test.err
				})
			if group != test.want || !errors.Is(err, test.wantErr) {
				t.Fatalf("group=%d error=%v, want %d/%v", group, err, test.want, test.wantErr)
			}
		})
	}
}

func darwinStartedGroupFixture(pid, group int32) *unix.KinfoProc {
	process := darwinKinfoFixture(int(pid))
	process.Eproc.Pgid = group
	// Exiting processes can lose Getpgid visibility before entering SZOMB.
	process.Proc.P_stat = 2
	return process
}

func TestDarwinProcessIdentityTreatsKinfoEIOThenEmptyAsExit(t *testing.T) {
	lookups := 0
	procInfoCalls := 0
	present, identity, err := observe(
		42,
		func(int32, int32, uint32, uint64, []byte) (int, error) {
			procInfoCalls++
			return -1, errors.New("unexpected proc_info call")
		},
		func(int) (*unix.KinfoProc, error) {
			lookups++
			if lookups == 1 {
				return nil, unix.EIO
			}
			return nil, nil
		},
	)
	if err != nil || present || identity != (Identity{}) {
		t.Fatalf("EIO-to-exit identity = (%t, %#v, %v), want false/zero/nil", present, identity, err)
	}
	if lookups != 2 || procInfoCalls != 0 {
		t.Fatalf("EIO-to-exit calls = lookups %d proc_info %d, want 2/0", lookups, procInfoCalls)
	}
}

func TestDarwinProcessIdentityRetriesProcInfoEIOForSameProcess(t *testing.T) {
	lookups := 0
	procInfoCalls := 0
	present, identity, err := observe(
		42,
		func(_ int32, _ int32, _ uint32, _ uint64, buffer []byte) (int, error) {
			procInfoCalls++
			if procInfoCalls == 1 {
				return -1, unix.EIO
			}
			copy(buffer, darwinUniqueIdentifierFixture(7, 11))
			return uniqueIDSize, nil
		},
		func(int) (*unix.KinfoProc, error) {
			lookups++
			return darwinKinfoFixture(42), nil
		},
	)
	if err != nil || !present {
		t.Fatalf("EIO-to-same-process identity = (%t, %#v, %v), want present/nil", present, identity, err)
	}
	if identity.StartToken != incarnation.DarwinLaunch(unix.Timeval{Sec: 10, Usec: 20}, 7) || identity.PIDVersion != 11 {
		t.Fatalf("refreshed identity = %#v", identity)
	}
	if lookups != 2 || procInfoCalls != 2 {
		t.Fatalf("EIO refresh calls = lookups %d proc_info %d, want 2/2", lookups, procInfoCalls)
	}
}

func TestDarwinProcessIdentityDoesNotHidePersistentEIO(t *testing.T) {
	lookups := 0
	present, _, err := observe(
		42,
		func(int32, int32, uint32, uint64, []byte) (int, error) {
			return -1, errors.New("unexpected proc_info call")
		},
		func(int) (*unix.KinfoProc, error) {
			lookups++
			return nil, unix.EIO
		},
	)
	if present || !errors.Is(err, unix.EIO) {
		t.Fatalf("persistent EIO identity = (%t, %v), want false/EIO", present, err)
	}
	if lookups != observationAttempts {
		t.Fatalf("persistent EIO lookups = %d, want %d", lookups, observationAttempts)
	}
}

func TestDarwinExecKeepsStableLaunchTokenWhilePIDVersionChanges(t *testing.T) {
	start := unix.Timeval{Sec: 10, Usec: 20}
	first := Identity{StartToken: incarnation.DarwinLaunch(start, 7), UniqueID: 7, PIDVersion: 11}
	second := Identity{StartToken: incarnation.DarwinLaunch(start, 7), UniqueID: 7, PIDVersion: 12}
	if first.StartToken != second.StartToken || first.PIDVersion == second.PIDVersion {
		t.Fatalf("exec identity changed stable token or kept pidversion: first=%#v second=%#v", first, second)
	}
	if !incarnation.Matches(second.StartToken, first.StartToken) {
		t.Fatal("stable launch identity did not survive exec")
	}
}

func darwinUniqueIdentifierFixture(uniqueID uint64, pidVersion int32) []byte {
	data := make([]byte, uniqueIDSize)
	binary.LittleEndian.PutUint64(data[16:24], uniqueID)
	binary.LittleEndian.PutUint32(data[32:36], uint32(pidVersion))
	return data
}

func darwinKinfoFixture(pid int) *unix.KinfoProc {
	process := &unix.KinfoProc{}
	process.Proc.P_pid = int32(pid)
	process.Proc.P_starttime = unix.Timeval{Sec: 10, Usec: 20}
	return process
}
