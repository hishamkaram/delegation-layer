package filedigest

import (
	"os"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
)

// Digest scratch bounds. The descriptor's stat size only chooses a buffer in
// this range; it never decides or records content identity.
const (
	minDigestScratch = 512
	maxDigestScratch = 32 << 10
)

func Read(f *os.File, limit int64) (string, int64, error) {
	info, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	return boundedio.DigestBounded(f, limit, make([]byte, digestScratchSize(info.Size())))
}

// digestScratchSize clamps a possibly stale size hint to the scratch bounds.
func digestScratchSize(hint int64) int {
	return int(min(max(hint, minDigestScratch), maxDigestScratch))
}
