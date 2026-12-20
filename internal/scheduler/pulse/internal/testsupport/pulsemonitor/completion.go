package pulsemonitor

import (
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
)

// Completion observes GoCron after the source callback, even when its wake
// buffer is full. The optional gate proves native shutdown joins an active run.
type Completion struct {
	Completed chan struct{}
	Entered   chan struct{}
	Release   chan struct{}
}

func (m *Completion) IncrementJob(_ uuid.UUID, _ string, _ []string, status gocron.JobStatus) {
	if status == gocron.Success {
		if m.Entered != nil {
			m.Entered <- struct{}{}
			<-m.Release
		}
		m.Completed <- struct{}{}
	}
}

func (*Completion) RecordJobTiming(time.Time, time.Time, uuid.UUID, string, []string) {}
