package pueue

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
)

// A completed generation is not complete while a recovery alias is partly
// published or partly removed: an orphan alias artifact is unfinished alias
// work, which only alias retirement may look past.
func TestPrivateCompletionRefusesPartialRecoveryAlias(t *testing.T) {
	for name, path := range map[string]func(string) string{
		"pending record": recoverybinding.PendingRecordPath,
		"pending config": recoverybinding.PendingConfigPath,
		"orphan config":  recoverybinding.ConfigPath,
	} {
		t.Run(name, func(t *testing.T) {
			fixture := supervisorfixture.New(t)
			binding := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath).Binding()
			if complete, err := generationhistory.Complete(fixture.StateRoot, binding); err != nil || !complete {
				t.Fatalf("fixture generation incomplete: complete=%t err=%v", complete, err)
			}
			fixturefiles.WriteBytes(t, path(fixture.StateRoot), []byte("{}"))
			if complete, err := generationhistory.Complete(fixture.StateRoot, binding); err != nil || complete {
				t.Fatalf("partial recovery alias accepted as complete: complete=%t err=%v", complete, err)
			}
		})
	}
}
