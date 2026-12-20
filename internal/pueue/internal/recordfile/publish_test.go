package recordfile_test

import (
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/publicationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
)

// An identical create-once winner is accepted only after the loser's barrier
// proves it, so a failed barrier is uncertain durability rather than a plain
// configuration failure, and the retry accepts the winner.
func TestIdenticalRecordWinnerIsAcceptedOnlyOnceAcknowledged(t *testing.T) {
	fixture := supervisorfixture.New(t)
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	rootfixture.Directory(t, base)
	destination := filepath.Join(base, "identical-winner.json")
	data := []byte(`{"winner":true}`)
	if err := recordfile.Publish(base, destination, data); err != nil {
		t.Fatal(err)
	}
	unblock := publicationfixture.BlockDirectoryBarrier(t, base)
	publicationfixture.AssertUnacknowledged(t, "identical record winner", recordfile.Publish(base, destination, data))
	unblock()
	fixturefiles.AssertUnchanged(t, destination, data, true)
	publicationfixture.AssertNoStageResidue(t, base)
	if err := recordfile.Publish(base, destination, data); err != nil {
		t.Fatalf("acknowledged identical winner was refused: %v", err)
	}
}
