package inputpoll_test

import (
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inputpoll"
)

func TestAReadTellsSilenceFromTheEnd(t *testing.T) {
	source, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := source.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	buffer := make([]byte, 8)
	started := time.Now()
	// The wait is one short step, however long the caller would allow.
	if count, ready, readErr := inputpoll.Read(t.Context(), source, buffer, time.Hour); count != 0 || ready || readErr != nil || time.Since(started) > time.Minute {
		t.Fatalf("silent pipe: %d %t %v", count, ready, readErr)
	}
	if _, err = writer.WriteString("four"); err != nil {
		t.Fatal(err)
	}
	if count, ready, readErr := inputpoll.Read(t.Context(), source, buffer, 0); string(buffer[:count]) != "four" || !ready || readErr != nil {
		t.Fatalf("written pipe: %d %t %v", count, ready, readErr)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ready, readErr := inputpoll.Read(t.Context(), source, buffer, 0); !ready || !errors.Is(readErr, io.EOF) {
		t.Fatalf("closed pipe: %t %v", ready, readErr)
	}
}

func TestDevicesAreNotSupported(t *testing.T) {
	for mode, want := range map[os.FileMode]bool{
		0: true, os.ModeNamedPipe: true, os.ModeSocket: true,
		os.ModeDevice | os.ModeCharDevice: false, os.ModeDevice: false, os.ModeDir: false,
	} {
		if inputpoll.Supported(mode) != want {
			t.Errorf("%s: want %t", mode, want)
		}
	}
}
