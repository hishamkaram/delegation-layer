package schedulefault

import (
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

type PublicationFault struct {
	faultfixture.BaseFaultInjector
	phase   string
	target  string
	failure error
	calls   int
}

func (f *PublicationFault) OnLink(_, destination string) error {
	if destination == f.target && f.phase == "absent" {
		f.calls++
		return f.failure
	}
	return nil
}

func (f *PublicationFault) OnAfterLinkDirBarrier(destination string) error {
	if destination != f.target || f.phase == "absent" {
		return nil
	}
	f.calls++
	if f.phase == "unreadable" {
		return errors.Join(f.failure, os.WriteFile(destination, []byte("corrupt winner"), 0o600))
	}
	return f.failure
}

func Publication(phase, target string, failure error) *PublicationFault {
	return &PublicationFault{phase: phase, target: target, failure: failure}
}
func (f *PublicationFault) Calls() int { return f.calls }

// PostLinkFault fails the barrier after outcome.json is linked, so
// the collection's own publication stays visible but unproven.
type PostLinkFault struct {
	faultfixture.BaseFaultInjector
	target  string
	refused int
}

func (f *PostLinkFault) OnPostLinkDirBarrier(destination string) error {
	if destination != f.target {
		return nil
	}
	f.refused++
	return errors.New("injected outcome publication barrier failure")
}

func PostLink(target string) *PostLinkFault { return &PostLinkFault{target: target} }
func (f *PostLinkFault) Refused() int       { return f.refused }

// DirectoryFault fails the proof of one task directory.
type DirectoryFault struct {
	faultfixture.BaseFaultInjector
	target string
}

func (f *DirectoryFault) OnDirBarrier(path string) error {
	if path == f.target {
		return errors.New("injected task directory proof failure")
	}
	return nil
}

func Directory(target string) *DirectoryFault { return &DirectoryFault{target: target} }
