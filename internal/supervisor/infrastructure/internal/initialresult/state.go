package initialresult

import (
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	residentcleanup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/retained"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// Snapshot is immutable after Done. A preflight has no preparation result.
type Snapshot struct {
	Outcome infrapreparation.PreparationOutcome
	Cause   error
}

// State is single-use. Its server holds the admission mutex for mutation and
// for reads before completion. Only the notification channels are shared.
type State struct {
	done, delivered        chan struct{}
	completed              bool
	result                 Snapshot
	terminal, acknowledged bool
}

func New() *State { return &State{done: make(chan struct{}), delivered: make(chan struct{})} }

func (s *State) Complete(outcome infrapreparation.PreparationOutcome, err error, closing, reconciling bool) {
	s.result = Snapshot{Outcome: outcome, Cause: err}
	s.completed = true
	s.terminal = err != nil && !residentcleanup.Retains(err) && !closing && outcome != (infrapreparation.PreparationOutcome{}) && !reconciling
	close(s.done)
}

// CompletePreflight wakes pending readers without manufacturing a legacy result.
func (s *State) CompletePreflight() {
	s.completed = true
	close(s.done)
}

func (s *State) Done() <-chan struct{}      { return s.done }
func (s *State) Completed() bool            { return s.completed }
func (s *State) Read() Snapshot             { return s.result }
func (s *State) Terminal() bool             { return s.terminal }
func (s *State) PendingDelivery() bool      { return s.terminal && !s.acknowledged }
func (s *State) Delivered() <-chan struct{} { return s.delivered }

// Acknowledge is called only after a successful replay response write.
func (s *State) Acknowledge() {
	if s.PendingDelivery() {
		s.acknowledged = true
		close(s.delivered)
	}
}

// Matches binds explicit replay to the selected owner, purpose and launch context.
func Matches(request ownerframe.OwnerRequest, inputs infrastartup.StartupInputs, selected infralaunch.LaunchContextReference) bool {
	return request.InitialResultFor == request.Owner && request.InitialResultFor != (infrastartup.StartupReference{}) &&
		request.PreparationOperation().Normalized() == inputs.Initial.Normalized() && selected == inputs.Context
}
