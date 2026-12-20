//go:build linux || darwin

package leasewire

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/fixturerecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopepoll"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
)

type Identity struct {
	PID   int    `json:"pid"`
	Token string `json:"token"`
}

func WriteIdentity(directory, name string, ref processidentity.ProcessRef) error {
	return fixturerecord.Publish(filepath.Join(directory, name+".json"), false, func(writer io.Writer) error {
		return json.NewEncoder(writer).Encode(Identity{PID: ref.PID(), Token: ref.StartToken()})
	})
}

func WaitFile(ctx context.Context, directory, name string) error {
	return scopepoll.UntilEmpty(ctx, 10*time.Millisecond, func() (bool, error) {
		_, err := os.Stat(filepath.Join(directory, name))
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return err == nil, err
	}, scopepoll.Sleep)
}
