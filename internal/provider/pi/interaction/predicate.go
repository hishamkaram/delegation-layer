package interaction

import (
	"errors"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

type interpreter struct{ mode string }

// NewInterpreter returns the interpreter of interactive tasks in mode.
func NewInterpreter(mode string) predicate.Interpreter { return interpreter{mode: mode} }

func (i interpreter) Reference() predicateref.PredicateRef {
	return picontract.InteractiveReference(i.mode)
}

func (i interpreter) Evaluate(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if !picontract.ValidMode(i.mode) || !input.Seal.Predicate.Equal(i.Reference()) {
		return taskinterpretation.Interpretation{}, taskfault.ErrIdentityMismatch
	}
	if err := exitrecord.ValidateProviderExitRecord(&input.Seal); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if raw == nil || out == nil {
		return taskinterpretation.Interpretation{}, task.ErrEvidenceFault
	}
	run, fault, err := replay(raw)
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if fault != nil {
		run.turns.Reject(fault)
	}
	result, err := run.turns.Interpret(input, raw, run.Complete() == nil, out)
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if diagnostic, ok := explain(fault); ok {
		result.Diagnostics = []outputdiagnostic.OutputDiagnostic{diagnostic}
	}
	switch {
	case run.blocked:
		result.Diagnostics = []outputdiagnostic.OutputDiagnostic{blockedStartup()}
	case run.declined:
		result.Diagnostics = append(result.Diagnostics, declinedDialog())
	}
	if run.askedAtExit {
		result.Diagnostics = append(result.Diagnostics, questionAtExit())
	}
	return result, nil
}

// replay reads the sealed output through the live protocol, as the runner does.
// fault is what the protocol refused; err is a failure to read the evidence.
func replay(raw predicate.Evidence) (run *protocol, fault, err error) {
	run = newReplay()
	stdoutErr := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		var refused error
		malformed, readErr := providerjson.ReadRecords(reader, func(value providerjson.Value, _ uint64) error {
			if refused == nil {
				_, refused = run.ReceiveRecord(value)
			} else {
				run.ObserveClosing(value)
			}
			return nil
		})
		// Like the runner, the first refusal decides.
		if fault = refused; fault == nil {
			fault = malformed
		}
		return readErr
	})
	return run, fault, errors.Join(stdoutErr, raw.Read(predicate.Stderr, providerjson.DrainReader))
}

var _ predicate.Interpreter = interpreter{}
