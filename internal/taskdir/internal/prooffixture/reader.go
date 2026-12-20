package prooffixture

import (
	"errors"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// EveryProofFault counts and fails every read-side proof in the store: a
// directory acknowledgement, a record acknowledgement and the connector
// closure verification. A reader that only reports must reach none of them.
type EveryProofFault struct {
	faultfixture.BaseFaultInjector
	proofs []string
}

func (f *EveryProofFault) fail(kind, path string) error {
	f.proofs = append(f.proofs, kind+":"+path)
	return errors.New("injected proof failure")
}

func (f *EveryProofFault) OnDirBarrier(path string) error { return f.fail("directory", path) }
func (f *EveryProofFault) OnPostLinkDirBarrier(path string) error {
	return f.fail("record", path)
}

func (f *EveryProofFault) OnConnectorVerificationBarrier(path string) error {
	return f.fail("closure", path)
}

func (f *EveryProofFault) Proofs() []string { return slices.Clone(f.proofs) }
