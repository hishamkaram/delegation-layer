//go:build darwin

package audittoken

import (
	"encoding/binary"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

const (
	words = 8
	size  = words * 4
)

func Encode(pid int, pidVersion int32) ([]byte, error) {
	if pid <= 0 || pidVersion < 0 {
		return nil, fmt.Errorf("%w: invalid Darwin audit-token identity PID=%d pidversion=%d", scopeerr.ErrUnverifiableLaunch, pid, pidVersion)
	}
	token := make([]byte, size)
	binary.LittleEndian.PutUint32(token[5*4:6*4], uint32(pid))
	binary.LittleEndian.PutUint32(token[7*4:8*4], uint32(pidVersion))
	return token, nil
}
