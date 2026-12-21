package stagefile

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
)

// Hooks reports stage faults before the caller may publish the file.
type Hooks interface {
	OnStageWrite(destPath string, data []byte) (int, error)
	OnStageBarrier(destPath string) error
	OnStageClose(destPath string) error
}

func Write(f *os.File, data []byte, destPath string, injector Hooks) error {
	toWrite := data
	if injector != nil {
		n, wErr := injector.OnStageWrite(destPath, data)
		if wErr != nil {
			return fmt.Errorf("injected stage write error: %w", wErr)
		}
		if n < 0 || n > len(data) {
			return errors.New("invalid injected write count")
		}
		if n < len(data) {
			toWrite = data[:n]
		}
	}
	n, wErr := f.Write(toWrite)
	if wErr != nil {
		return fmt.Errorf("writing stage file: %w", wErr)
	}
	if n < len(data) {
		return errors.New("short write on stage file")
	}
	return nil
}

// BarrierAndClose consumes the stage even when a barrier or hook fails.
func BarrierAndClose(f *os.File, destPath string, injector Hooks) (resultErr error) {
	defer func() {
		if err := f.Close(); err != nil {
			resultErr = prooferr.JoinOutcome(resultErr, fmt.Errorf("closing stage file: %w", err))
		}
	}()
	if injector != nil {
		if bErr := injector.OnStageBarrier(destPath); bErr != nil {
			return fmt.Errorf("injected stage barrier error: %w", bErr)
		}
	}
	if bErr := diskbarrier.BarrierFile(f); bErr != nil {
		return fmt.Errorf("syncing stage file: %w", bErr)
	}

	if injector != nil {
		if cErr := injector.OnStageClose(destPath); cErr != nil {
			return fmt.Errorf("injected stage close error: %w", cErr)
		}
	}
	return nil
}

func WriteReader(f *os.File, r io.Reader, dest string, inj Hooks) error {
	buffer := make([]byte, 32*1024)
	for {
		n, err := r.Read(buffer)
		if n > 0 {
			if e := Write(f, buffer[:n], dest, inj); e != nil {
				return e
			}
		}
		if prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, io.EOF) }) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
