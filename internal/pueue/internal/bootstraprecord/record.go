package bootstraprecord

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/restartrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

const Name = "bootstrap.pending"

type Record struct {
	SchemaVersion  int                   `json:"schema_version"`
	Restart        *PairRestartIntent    `json:"restart,omitempty"`
	RuntimeRestart *restartrecord.Record `json:"runtime_restart,omitempty"`
	DrainV1        *drainrecord.Record   `json:"drain_v1,omitempty"`
}

func Path(stateRoot string) string {
	return filepath.Join(stateRoot, privatepath.SupervisorDirectory, Name)
}

// Initial bootstrap/recovery permissions belong only to the legacy forms.
// Runtime intent is an admission fence, never configuration repair authority.
func LegacyPending(stateRoot string) (bool, error) {
	record, found, err := Read(stateRoot)
	return found && record.RuntimeRestart == nil && record.DrainV1 == nil, err
}

func Read(stateRoot string) (Record, bool, error) {
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot {
		return Record{}, false, protocol.ErrConfiguration
	}
	data, err := recordfile.Read(Path(stateRoot), protocol.MaxControlBytes)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, err
	}
	var record Record
	if err = controlrecord.DecodeStrict(data, &record); err != nil {
		return Record{}, false, prooferr.Classify(protocol.ErrBinding, err)
	}
	if record.SchemaVersion != task.SchemaVersion {
		return Record{}, false, fmt.Errorf("%w: unsupported private bootstrap journal schema %d", taskfault.ErrUnsupportedSchema, record.SchemaVersion)
	}
	if err = Validate(stateRoot, record); err != nil {
		return Record{}, false, err
	}
	return record, true, nil
}

func Validate(stateRoot string, record Record) error {
	variants := 0
	if record.Restart != nil {
		variants++
	}
	if record.RuntimeRestart != nil {
		variants++
	}
	if record.DrainV1 != nil {
		variants++
	}
	if variants > 1 {
		return protocol.ErrBinding
	}
	if record.DrainV1 != nil {
		if err := drainrecord.Validate(stateRoot, *record.DrainV1); err != nil {
			return err
		}
	}
	if record.Restart != nil {
		if err := ValidatePairRestart(stateRoot, *record.Restart); err != nil {
			return err
		}
	}
	if record.RuntimeRestart != nil {
		if err := restartrecord.Validate(stateRoot, *record.RuntimeRestart); err != nil {
			return err
		}
	}
	return nil
}

func RuntimePending(record Record) bool {
	return record.RuntimeRestart != nil && record.RuntimeRestart.Phase != restartstate.RuntimeRestartReady
}
