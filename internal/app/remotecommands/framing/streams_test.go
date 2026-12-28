package framing

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"

	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	remotewire "github.com/hishamkaram/delegation-layer/internal/remote/wire"
)

// The idle deadline runs on fake time in both incomplete-frame tests, so it
// cannot expire before the test has written the partial frame.
func TestRemoteInputBoundsIncompleteControlFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader, writer := io.Pipe()
		defer func() {
			if err := writer.Close(); err != nil {
				t.Error(err)
			}
		}()
		bounded, err := NewInput(t.Context(), reader, 20*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		result := make(chan error, 1)
		go func() { _, readErr := (remotewire.Framer{Reader: bounded}).ReadRequest(); result <- readErr }()
		var header [4]byte
		binary.BigEndian.PutUint32(header[:], 10)
		if _, err = writer.Write(header[:]); err != nil {
			t.Fatal(err)
		}
		select {
		case err = <-result:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("unbounded or wrong read error: %v", err)
			}
		case <-time.After(time.Second):
			if closeErr := reader.Close(); closeErr != nil {
				t.Error(closeErr)
			}
			t.Fatal("incomplete control frame exceeded idle bound")
		}
	})
}

func TestRemoteInputBoundsIncompleteDataFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader, writer := io.Pipe()
		defer func() {
			if err := writer.Close(); err != nil {
				t.Error(err)
			}
		}()
		bounded, err := NewInput(t.Context(), reader, 20*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		result := make(chan error, 1)
		go func() { _, readErr := (remotewire.Framer{Reader: bounded}).ReadData(); result <- readErr }()
		var header [4]byte
		binary.BigEndian.PutUint32(header[:], remoteprotocol.MaxDataBytes)
		if _, err = writer.Write(append(header[:], byte(1))); err != nil {
			t.Fatal(err)
		}
		select {
		case err = <-result:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("wrong data read error: %v", err)
			}
		case <-time.After(time.Second):
			if closeErr := reader.Close(); closeErr != nil {
				t.Error(closeErr)
			}
			t.Fatal("incomplete data frame exceeded idle bound")
		}
	})
}

func TestRemoteInputHonorsOverallDeadline(t *testing.T) {
	reader, writer := io.Pipe()
	defer func() {
		if err := writer.Close(); err != nil {
			t.Error(err)
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	bounded, err := NewInput(ctx, reader, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var data [1]byte
	_, err = bounded.Read(data[:])
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("overall deadline lost: %v", err)
	}
}

func TestRemoteOutputBoundsUnreadResponse(t *testing.T) {
	reader, writer := io.Pipe()
	defer func() {
		if err := reader.Close(); err != nil {
			t.Error(err)
		}
	}()
	bounded, err := NewOutput(t.Context(), writer, 20*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	_, err = bounded.Write([]byte("response"))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unread response lost idle bound: %v", err)
	}
}
