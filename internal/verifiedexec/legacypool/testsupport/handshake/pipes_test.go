package handshake

import (
	"errors"
	"os"
	"testing"
)

func TestOpenChildPipesClosesTheFirstPairWhenTheSecondFails(t *testing.T) {
	errSecond := errors.New("sentinel failure of the second pipe")
	var firstIn, firstOut *os.File
	calls := 0
	_, err := Open(func() (*os.File, *os.File, error) {
		calls++
		if calls == 2 {
			return nil, nil, errSecond
		}
		var pipeErr error
		if firstIn, firstOut, pipeErr = os.Pipe(); pipeErr != nil {
			t.Fatalf("setup blocked: os.Pipe: %v", pipeErr)
		}
		return firstIn, firstOut, nil
	})
	if !errors.Is(err, errSecond) {
		t.Fatalf("openChildPipes gave %v; want the second pipe's sentinel", err)
	}
	for name, end := range map[string]*os.File{"child stdin end": firstIn, "start end": firstOut} {
		if _, statErr := end.Stat(); !errors.Is(statErr, os.ErrClosed) {
			t.Errorf("the %s of the first pair after the failure: %v; want it closed", name, statErr)
		}
	}
}
