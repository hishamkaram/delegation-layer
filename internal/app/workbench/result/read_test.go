package result

import (
	"bytes"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
)

func TestPublishedPrefixValidatesBytesBeyondDisplayedPrefix(t *testing.T) {
	data := []byte("visible prefix and undisplayed authoritative tail")
	descriptor := taskpayload.PayloadDescriptor{Basename: "result.txt", Length: int64(len(data)), SHA256: taskdigest.ComputeSHA256(data)}
	got, err := readPublishedPrefix(t.Context(), bytes.NewReader(data), descriptor, 7)
	if err != nil || string(got.Data) != "visible" || !got.Truncated || got.TotalBytes != int64(len(data)) {
		t.Fatalf("bounded preview = %+v, %v", got, err)
	}
	data[len(data)-1] ^= 1
	got, err = readPublishedPrefix(t.Context(), bytes.NewReader(data), descriptor, 7)
	if !errors.Is(err, task.ErrEvidenceFault) || len(got.Data) != 0 {
		t.Fatalf("corrupt hidden tail exposed trusted prefix: %+v, %v", got, err)
	}
}
