package volumeorigin

import (
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/ebitengine/purego"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"golang.org/x/sys/unix"
)

const dataMount = "/System/Volumes/Data"

// Observe only supports the local writable startup Data volume. A removable
// disk, network share or disk image cannot establish this invariant.
func Observe(f *os.File, d Directory) (Observation, bool, error) {
	defer runtime.KeepAlive(f)
	var held, data unix.Stat_t
	var fs unix.Statfs_t
	fd := int(f.Fd())
	if err := unix.Fstat(fd, &held); err != nil {
		return Observation{}, false, err
	}
	if uint64(held.Dev) != d.Device || held.Ino != d.Inode {
		return Observation{}, false, recordfault.ErrIdentityMismatch
	}
	if err := unix.Fstatfs(fd, &fs); err != nil {
		return Observation{}, false, err
	}
	if unix.ByteSliceToString(fs.Mntonname[:]) != dataMount || unix.ByteSliceToString(fs.Fstypename[:]) != "apfs" ||
		fs.Flags&(unix.MNT_LOCAL|unix.MNT_RDONLY) != unix.MNT_LOCAL {
		return Observation{}, false, nil
	}
	if err := unix.Stat(dataMount, &data); err != nil {
		return Observation{}, false, err
	}
	if data.Dev != held.Dev {
		return Observation{}, false, recordfault.ErrIdentityMismatch
	}
	boot, err := bootid.Current()
	if err != nil {
		return Observation{}, false, err
	}
	o := Observation{Directory: d, Boot: boot, BirthSeconds: held.Btim.Sec, BirthNanos: held.Btim.Nsec}
	timeout := unix.Timespec{Sec: 1}
	// Darwin gethostuuid(2) writes exactly uuid_t and reads one timespec.
	addr, err := purego.Dlsym(purego.RTLD_DEFAULT, "gethostuuid")
	if err != nil {
		return Observation{}, false, err
	}
	var getHostUUID func(*[16]byte, *unix.Timespec) int32
	purego.RegisterFunc(&getHostUUID, addr)
	if getHostUUID(&o.Machine, &timeout) != 0 {
		return Observation{}, false, errors.New("reading macOS machine identity failed")
	}
	o.Volume, err = volumeID(f.Fd())
	if err != nil {
		return Observation{}, false, err
	}
	return o, true, nil
}

// fgetattrlist(2) returns the packed length, attribute_set_t and uuid_t.
// Check the returned mask and byte count before interpreting the UUID.
func volumeID(fd uintptr) ([16]byte, error) {
	attrs := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: unix.ATTR_CMN_RETURNED_ATTRS, Volattr: unix.ATTR_VOL_UUID | unix.ATTR_VOL_INFO}
	type volumeReply struct {
		Length   uint32
		Returned [5]uint32
		UUID     [16]byte
	}
	addr, err := purego.Dlsym(purego.RTLD_DEFAULT, "fgetattrlist")
	if err != nil {
		return [16]byte{}, err
	}
	var getAttributes func(int32, *unix.Attrlist, *volumeReply, uintptr, uintptr) int32
	purego.RegisterFunc(&getAttributes, addr)
	var reply volumeReply
	if getAttributes(int32(fd), &attrs, &reply, 40, 0) != 0 {
		return [16]byte{}, errors.New("reading macOS volume identity failed")
	}
	if reply.Length != 40 || reply.Returned != [5]uint32{unix.ATTR_CMN_RETURNED_ATTRS, unix.ATTR_VOL_UUID} {
		return [16]byte{}, fmt.Errorf("%w: missing volume identity", recordfault.ErrIdentityMismatch)
	}
	return reply.UUID, nil
}
