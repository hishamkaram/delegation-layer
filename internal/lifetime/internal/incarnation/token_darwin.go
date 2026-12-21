//go:build darwin

package incarnation

import (
	"strconv"

	"golang.org/x/sys/unix"
)

func DarwinTimestamp(start unix.Timeval) string {
	return legacyDarwinPrefix + strconv.FormatInt(start.Sec, 10) + ":" + strconv.FormatInt(int64(start.Usec), 10)
}

func DarwinLaunch(start unix.Timeval, uniqueID uint64) string {
	return darwinV2Prefix +
		strconv.FormatInt(start.Sec, 10) + ":" +
		strconv.FormatInt(int64(start.Usec), 10) + ":" +
		strconv.FormatUint(uniqueID, 10)
}
