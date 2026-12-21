package configrecord_test

import (
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/publicationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
)

func TestIdenticalConfigWinnerIsAcceptedOnlyOnceAcknowledged(t *testing.T) {
	fixture := supervisorfixture.New(t)
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	rootfixture.Directory(t, base)
	configPath := supervisorroot.ConfigPath(fixture.StateRoot)
	source := configfixture.ConfigYAML(base)
	if err := configrecord.Create(configPath, base, source); err != nil {
		t.Fatal(err)
	}
	unblock := publicationfixture.BlockDirectoryBarrier(t, base)
	publicationfixture.AssertUnacknowledged(t, "identical config winner", configrecord.Create(configPath, base, source))
	unblock()
	fixturefiles.AssertUnchanged(t, configPath, []byte(source), true)
	publicationfixture.AssertNoStageResidue(t, base)
	if err := configrecord.Create(configPath, base, source); err != nil {
		t.Fatalf("acknowledged identical config winner was refused: %v", err)
	}
}
