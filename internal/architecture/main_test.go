package architecture

import (
	"fmt"
	"os"
	"syscall"
	"testing"
)

// Go 1.27.5's go/types reads Named.fromRHS in isComplete while another
// checker can write it in unpack. Keep a single type graph, but serialize
// checker access to it. x/tools v0.52.0 sizes its go/packages semaphore
// at package initialization, before TestMain or -test.cpu takes effect.
//
// Temporary workaround owned by this architecture suite. Remove when the
// pinned checker safely handles TestSharedIteratorResult in parallel.
// Recheck the semaphore when changing x/tools. No runtime tests run here.
func TestMain(m *testing.M) {
	if os.Getenv("GOMAXPROCS") != "1" {
		path, err := os.Executable()
		if err == nil {
			err = os.Setenv("GOMAXPROCS", "1")
		}
		if err == nil {
			err = syscall.Exec(path, os.Args, os.Environ())
		}
		fmt.Fprintln(os.Stderr, "restart architecture tests for serial type checking:", err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}
