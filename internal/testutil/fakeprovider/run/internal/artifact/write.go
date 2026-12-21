package artifact

import (
	"errors"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/run/internal/streamwrite"
)

func Name(child bool, name string) string {
	if child {
		return "child." + name
	}
	return name
}

func First(path string, data []byte) error {
	err := Exclusive(path, data)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	return err
}

func WriteJSON(path string, value any) error {
	data, err := controlrecord.MarshalCanonical(value)
	if err != nil {
		return err
	}
	return Write(path, data)
}

func Write(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	writeErr := streamwrite.All(f, data)
	return errors.Join(writeErr, f.Sync(), f.Close())
}

func Exclusive(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	writeErr := streamwrite.All(f, data)
	return errors.Join(writeErr, f.Sync(), f.Close())
}

func Atomic(path string, data []byte) error {
	tmp := fmt.Sprintf("%s.tmp.%d", path, os.Getpid())
	if err := Write(tmp, data); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	return nil
}
