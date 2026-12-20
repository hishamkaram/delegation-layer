package proofcounter

import (
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// Counter counts every durability proof a command issues.
type Counter struct {
	faultfixture.BaseFaultInjector
	proofs []string
}

func (c *Counter) OnDirBarrier(path string) error {
	c.proofs = append(c.proofs, path)
	return nil
}

func (c *Counter) OnPostLinkDirBarrier(path string) error {
	c.proofs = append(c.proofs, path)
	return nil
}

func (c *Counter) Paths() []string { return slices.Clone(c.proofs) }
