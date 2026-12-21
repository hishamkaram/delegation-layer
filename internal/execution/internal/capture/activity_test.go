package capture

import (
	"strings"
	"testing"
)

func TestCaptureActivityCountsPartialBytesBeforeWriterFailure(t *testing.T) {
	activity := 0
	r := activityReader{Reader: strings.NewReader("partial"), activity: func() { activity++ }}
	var buffer [3]byte
	n, err := r.Read(buffer[:])
	if n != 3 || err != nil || activity != 1 {
		t.Fatalf("read=%d %v activity=%d", n, err, activity)
	}
}
