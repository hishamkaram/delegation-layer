package bootstraprecord

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
)

// These first-supporting-build bytes are the permanent drain-v1 compatibility
// fixtures. Read them in future builds; never regenerate them per release.
func TestUpgradeDrainV1FrozenPhaseBytes(t *testing.T) {
	for _, phase := range []upgradestate.UpgradePhase{upgradestate.UpgradeDraining, upgradestate.UpgradeAwaitingInstallation, upgradestate.UpgradeAuthorized, upgradestate.UpgradeMigrating} {
		t.Run(string(phase), func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", "upgrade-v1", string(phase)+".json"))
			if err != nil {
				t.Fatal(err)
			}
			var record Record
			if err = controlrecord.DecodeStrict(data, &record); err != nil {
				t.Fatal(err)
			}
			if record.DrainV1 == nil || record.DrainV1.Phase != phase || record.DrainV1.OperationID != upgradestate.UpgradeOperationID("upgrade-v1:"+strings.Repeat("2", 32)) {
				t.Fatal("frozen phase decoded a different subject")
			}
			if err = drainrecord.Validate("/state", *record.DrainV1); err != nil {
				t.Fatal(err)
			}
			encoded, err := controlrecord.MarshalCanonical(record)
			if err != nil || !bytes.Equal(encoded, data) {
				t.Fatalf("frozen drain-v1 encoding changed: err=%v", err)
			}
		})
	}
}
