package replacement

import (
	"os"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// CheckPermissions declines files with local extended attributes or ACLs.
// Darwin records provenance on ordinary new files as well.
func CheckPermissions(file *os.File) error {
	fd := int(file.Fd())
	const provenance = "com.apple.provenance\x00"
	var attrs [len(provenance)]byte
	size, err := unix.Flistxattr(fd, attrs[:])
	if err != nil {
		return err
	}
	if size != 0 && string(attrs[:size]) != provenance {
		return os.ErrPermission
	}

	address, err := purego.Dlsym(purego.RTLD_DEFAULT, "fgetattrlist")
	if err != nil {
		return err
	}
	// Darwin sys/attr.h: uint32 buffer length followed by attrreference_t
	// (int32 offset and uint32 length). Only accept an empty ACL payload.
	var read func(int32, *unix.Attrlist, *[3]uint32, uintptr, uintptr) int32
	purego.RegisterFunc(&read, address)
	request := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: unix.ATTR_CMN_EXTENDED_SECURITY}
	var result [3]uint32
	if read(int32(fd), &request, &result, 12, 0) != 0 || result[0] != 12 || result[2] != 0 {
		return os.ErrPermission
	}
	return nil
}
