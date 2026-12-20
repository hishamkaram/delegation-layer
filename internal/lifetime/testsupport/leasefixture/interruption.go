//go:build linux || darwin

package leasefixture

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/fixturerecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/leasewire"
)

func (p *shutdownLeaseProof) awaitDriverInterruption(ctx context.Context, gate string) error {
	owner, cli := p.refs["owner"], p.refs["cli"]
	record := leasewire.DriverRecord{Directory: p.directory.Path(), Owner: leasewire.Identity{PID: owner.PID(), Token: owner.StartToken()}, CLI: leasewire.Identity{PID: cli.PID(), Token: cli.StartToken()}}
	if err := fixturerecord.Publish(filepath.Join(gate, "ready.json"), false, func(writer io.Writer) error { return json.NewEncoder(writer).Encode(record) }); err != nil {
		return err
	}
	<-ctx.Done()
	return ctx.Err()
}
