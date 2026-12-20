package birth

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Proposal collects only the inputs for a fresh root owner. A join must
// use the accepted attempt's original deadline and never mint another epoch.
type Proposal struct {
	Artifacts infrastartup.Artifacts
	Context   infralaunch.LaunchContextReference
	Initial   infrastartup.InitialOperation
	Deadline  time.Time
	Producer  infrastartup.ProducerKind
}

// Next constructs the next immutable intent, without publishing or starting it.
func (p Proposal) Next(pin taskdir.RootPin, last uint64) (infrastartup.StartupIntent, error) {
	if err := ValidateProducer(p.Initial, p.Producer); err != nil {
		return infrastartup.StartupIntent{}, err
	}
	if last == ^uint64(0) {
		return infrastartup.StartupIntent{}, infraorigin.ErrIdentity
	}
	boot, err := bootid.Current()
	if err != nil {
		return infrastartup.StartupIntent{}, err
	}
	epoch, err := randomid.NewTaskID()
	if err != nil {
		return infrastartup.StartupIntent{}, err
	}
	inputs := infrastartup.StartupInputs{Kind: infrastartup.StartupRootOwner, Initial: p.Initial, Root: pin.Root(), RootID: pin.RootID(), RootDevice: pin.Device(), RootInode: pin.Inode(), BootID: boot, Artifacts: p.Artifacts, Context: p.Context}
	if p.Initial.RequiresOutsideProducer() {
		inputs.RuntimeProducer = p.Producer
	}
	digest, err := inputs.Digest()
	if err != nil {
		return infrastartup.StartupIntent{}, err
	}
	protocol := infraprotocol.RecordProtocolVersion
	intent := infrastartup.StartupIntent{Protocol: protocol, Sequence: last + 1, Epoch: epoch, Inputs: inputs, InputsSHA256: digest, AcceptedAt: time.Now().UTC().Format(time.RFC3339Nano), Deadline: p.Deadline.UTC().Format(time.RFC3339Nano)}
	return intent, intent.Validate()
}
