package restorestream

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"testing/iotest"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/archivefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

const fixtureVersion = "4.0.4"

func TestPrivateRestoreStreamPreservesReadAndCancellationFaults(t *testing.T) {
	data, err := os.ReadFile("../../testdata/status-4.0.4-queued.json")
	if err != nil {
		t.Fatal(err)
	}
	fault := errors.New("restore read failed")
	for _, compressed := range []bool{false, true} {
		payload := data
		if compressed {
			payload = archivefixture.Gzip(t, data)
		}
		for _, offset := range []int{0, len(payload) / 2, len(payload)} {
			reader := io.MultiReader(bytes.NewReader(payload[:offset]), iotest.ErrReader(fault))
			got, readErr := Parse(t.Context(), reader, compressed, fixtureVersion)
			if !errors.Is(readErr, fault) || errors.Is(readErr, protocol.ErrPrivateRestoreCorrupt) || len(got.Jobs) != 0 || len(got.Groups) != 0 {
				t.Fatalf("read fault lost: compressed=%t offset=%d err=%v", compressed, offset, readErr)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		reader := privateRestoreCancelReader{reader: bytes.NewReader(payload), cancel: cancel}
		got, readErr := Parse(ctx, reader, compressed, fixtureVersion)
		cancel()
		if !errors.Is(readErr, context.Canceled) || errors.Is(readErr, protocol.ErrPrivateRestoreCorrupt) || len(got.Jobs) != 0 {
			t.Fatalf("cancellation during read: %v", readErr)
		}
	}
}

func TestPrivateRestoreKeepsConcurrentReadCancellationAndParserFaults(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		fault := errors.New("independent input read fault")
		reader := privateRestoreCombinedFaultReader{cancel: cancel, fault: fault}
		got, err := Parse(ctx, reader, compressed, fixtureVersion)
		cancel()
		if !errors.Is(err, context.Canceled) || !errors.Is(err, fault) || errors.Is(err, protocol.ErrPrivateRestoreCorrupt) || len(got.Jobs) != 0 || len(got.Groups) != 0 {
			t.Fatalf("concurrent causes lost or mislabeled: compressed=%t err=%v", compressed, err)
		}
	}
}

type privateRestoreCombinedFaultReader struct {
	cancel context.CancelFunc
	fault  error
}

func (r privateRestoreCombinedFaultReader) Read(buffer []byte) (int, error) {
	n := copy(buffer, "!")
	r.cancel()
	return n, r.fault
}

func TestPrivateRestoreClassifiesSourceTruncationAsReadFault(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		got, err := Parse(t.Context(), iotest.ErrReader(io.ErrUnexpectedEOF), compressed, fixtureVersion)
		if !errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, protocol.ErrPrivateRestoreCorrupt) || len(got.Jobs) != 0 {
			t.Fatalf("input I/O failure became decoder corruption: compressed=%t err=%v", compressed, err)
		}
	}
}

type privateRestoreCancelReader struct {
	reader io.Reader
	cancel context.CancelFunc
}

func (r privateRestoreCancelReader) Read(buffer []byte) (int, error) {
	n, err := r.reader.Read(buffer)
	r.cancel()
	return n, err
}
