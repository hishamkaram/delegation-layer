package stagefixture

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

type Failure uint8

const (
	Write Failure = 1 << iota
	Barrier
	Close
	PostLink
	Cleanup
)

func Inject(failures Failure) *Stage {
	return &Stage{failStageWrite: failures&Write != 0, failStageBarrier: failures&Barrier != 0, failStageClose: failures&Close != 0, failPostLinkDir: failures&PostLink != 0, failCleanup: failures&Cleanup != 0}
}

func (t *Stage) AllowPostLink() { t.failPostLinkDir = false }

type Stage struct {
	faultfixture.BaseFaultInjector
	failStageWrite   bool
	failStageBarrier bool
	failStageClose   bool
	failPostLinkDir  bool
	failCleanup      bool
}

func (t *Stage) OnStageWrite(_ string, data []byte) (int, error) {
	if t.failStageWrite {
		return 0, errors.New("injected stage write error")
	}
	return len(data), nil
}

func (t *Stage) OnStageBarrier(_ string) error {
	if t.failStageBarrier {
		return errors.New("injected stage barrier error")
	}
	return nil
}

func (t *Stage) OnStageClose(_ string) error {
	if t.failStageClose {
		return errors.New("injected stage close error")
	}
	return nil
}

func (t *Stage) OnPostLinkDirBarrier(_ string) error {
	if t.failPostLinkDir {
		return errors.New("injected post link dir barrier error")
	}
	return nil
}

func (t *Stage) OnCleanupUnlink(_ string) error {
	if t.failCleanup {
		return errors.New("injected cleanup unlink error")
	}
	return nil
}
