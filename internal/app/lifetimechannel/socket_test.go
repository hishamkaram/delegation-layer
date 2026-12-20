package lifetimechannel

import (
	"errors"
	"io"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLifetimeControlPairIsDuplex(t *testing.T) {
	cleanup := func(t *testing.T, resource io.Closer) {
		t.Helper()
		t.Cleanup(func() {
			if err := resource.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
				t.Errorf("close test resource: %v", err)
			}
		})
	}
	parent, childFile, err := Pair()
	if err != nil {
		t.Fatal(err)
	}
	cleanup(t, parent)
	cleanup(t, childFile)
	childFD, err := unix.Dup(int(childFile.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	child, err := FromFD(childFD)
	if err != nil {
		t.Fatal(err)
	}
	cleanup(t, child)
	if _, err = childFile.Stat(); err != nil {
		t.Fatalf("retained child descriptor is invalid: %v", err)
	}

	parentWrite := []byte("parent")
	childWrite := []byte("child")
	writeErr := make(chan error, 2)
	go func() {
		_, parentWriteErr := parent.Write(parentWrite)
		writeErr <- parentWriteErr
	}()
	gotParent := make([]byte, len(parentWrite))
	if _, err = io.ReadFull(child, gotParent); err != nil {
		t.Fatal(err)
	}
	go func() {
		_, childWriteErr := child.Write(childWrite)
		writeErr <- childWriteErr
	}()
	gotChild := make([]byte, len(childWrite))
	if _, err = io.ReadFull(parent, gotChild); err != nil {
		t.Fatal(err)
	}
	if err = <-writeErr; err != nil {
		t.Fatal(err)
	}
	if err = <-writeErr; err != nil {
		t.Fatal(err)
	}
	if string(gotParent) != string(parentWrite) || string(gotChild) != string(childWrite) {
		t.Fatalf("duplex payloads = %q / %q", gotParent, gotChild)
	}
}
