package descriptorprobe

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	"golang.org/x/sys/unix"
)

const (
	queueMaintenanceDescriptorMarkerName = ".queue-maintenance-descriptor-check"
	queueMaintenanceDescriptorResultName = ".queue-maintenance-descriptor-result"
	queueMaintenanceDescriptorMinimum    = 200
)

func Record(args []string) error {
	root := ""
	for index := 0; index+1 < len(args); index++ {
		if args[index] == "--root" {
			root = args[index+1]
			break
		}
	}
	if root == "" {
		return nil
	}
	markerPath := filepath.Join(root, queueMaintenanceDescriptorMarkerName)
	data, err := os.ReadFile(markerPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	fd, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || fd < 3 {
		return errors.Join(queueprotocol.ErrConfiguration, err)
	}
	state := "inherited\n"
	if _, err = unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); errors.Is(err, unix.EBADF) {
		state = "closed\n"
	} else if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(root, queueMaintenanceDescriptorResultName), []byte(state), 0o600)
}

func open(t *testing.T) *os.File {
	t.Helper()
	source, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	fd, duplicateErr := unix.FcntlInt(source.Fd(), unix.F_DUPFD_CLOEXEC, queueMaintenanceDescriptorMinimum)
	if closeErr := source.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if duplicateErr != nil {
		t.Fatal(duplicateErr)
	}
	descriptor := os.NewFile(uintptr(fd), "queue-maintenance-unrelated-parent-descriptor")
	if descriptor == nil {
		if closeErr := unix.Close(fd); closeErr != nil {
			t.Error(closeErr)
		}
		t.Fatal("duplicate descriptor could not be wrapped")
	}
	t.Cleanup(func() {
		if closeErr := descriptor.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	flags, err := unix.FcntlInt(descriptor.Fd(), unix.F_GETFD, 0)
	if err != nil {
		t.Fatal(err)
	}
	if flags&unix.FD_CLOEXEC == 0 {
		t.Fatal("unrelated parent descriptor is not guarded by FD_CLOEXEC")
	}
	return descriptor
}

func Mark(t *testing.T, root string) *os.File {
	t.Helper()
	descriptor := open(t)
	err := os.WriteFile(
		filepath.Join(root, queueMaintenanceDescriptorMarkerName),
		[]byte(strconv.FormatUint(uint64(descriptor.Fd()), 10)+"\n"),
		0o600,
	)
	if err != nil {
		t.Fatal(err)
	}
	return descriptor
}

func RequireClosedInChild(t *testing.T, root string, descriptor *os.File) {
	t.Helper()
	result, err := os.ReadFile(filepath.Join(root, queueMaintenanceDescriptorResultName))
	if err != nil {
		t.Fatal(err)
	}
	if string(result) != "closed\n" {
		t.Fatalf("unrelated parent descriptor state in maintenance helper = %q", result)
	}
	if _, err = unix.FcntlInt(descriptor.Fd(), unix.F_GETFD, 0); err != nil {
		t.Fatalf("maintenance launch closed the parent's descriptor: %v", err)
	}
}
