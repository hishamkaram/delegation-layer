package filedigest

import (
	"testing"
)

func TestDigestScratchSizeClampsUntrustedHint(t *testing.T) {
	for hint, want := range map[int64]int{
		-1:                     minDigestScratch,
		0:                      minDigestScratch,
		minDigestScratch - 1:   minDigestScratch,
		4096:                   4096,
		maxDigestScratch:       maxDigestScratch,
		maxDigestScratch + 1:   maxDigestScratch,
		int64(^uint64(0) >> 1): maxDigestScratch,
	} {
		if got := digestScratchSize(hint); got != want {
			t.Fatalf("digestScratchSize(%d) = %d, want %d", hint, got, want)
		}
	}
}
