package environment

import (
	"fmt"
	"strings"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

const MaxBytes = 4 << 20

// Encode preserves each entry's exact bytes, including non-UTF-8
// values, as NUL-terminated entries. Native environment entries hold no NUL.
func Encode(environment []string) ([]byte, error) {
	var b strings.Builder
	for _, entry := range environment {
		if strings.ContainsRune(entry, 0) {
			return nil, fmt.Errorf("%w: environment entry contains NUL", infraorigin.ErrIdentity)
		}
		b.WriteString(entry)
		b.WriteByte(0)
	}
	if b.Len() > MaxBytes {
		return nil, fmt.Errorf("%w: environment exceeds its size limit", infraorigin.ErrIdentity)
	}
	return []byte(b.String()), nil
}

func Decode(data []byte) ([]string, error) {
	if len(data) == 0 {
		return []string{}, nil
	}
	if data[len(data)-1] != 0 {
		return nil, fmt.Errorf("%w: truncated environment", infraorigin.ErrIdentity)
	}
	return strings.Split(string(data[:len(data)-1]), "\x00"), nil
}
