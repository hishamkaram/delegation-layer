package evaluation

import (
	"errors"
	"fmt"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/drain"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/turn"
)

type fixtureV2 struct{}

// Predicate returns the finite provider's exact v2 interpreter.
func Predicate() predicate.Interpreter { return fixtureV2{} }

func (fixtureV2) Reference() predicateref.PredicateRef {
	return predicateref.PredicateRef{Adapter: fakeprovider.Provider, Mode: fakeprovider.Mode, Version: fakeprovider.Version, SHA256: fakeprovider.ContractDigest()}
}

func (v fixtureV2) Evaluate(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	ref := v.Reference()
	if !input.Seal.Predicate.Equal(ref) {
		return taskinterpretation.Interpretation{}, fmt.Errorf("%w: fixture v2 seal predicate mismatch", taskfault.ErrIdentityMismatch)
	}
	if err := exitrecord.ValidateProviderExitRecord(&input.Seal); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if raw == nil {
		return taskinterpretation.Interpretation{}, errors.New("nil fixture evidence")
	}
	if out == nil {
		return taskinterpretation.Interpretation{}, errors.New("nil fixture answer sink")
	}

	state := turn.New(input.Seal.TaskID, input.ExpectedSession, input.RecordedSession, func(text string) error {
		n, err := io.WriteString(out, text)
		if err == nil && n != len(text) {
			return io.ErrShortWrite
		}
		return err
	})
	stdoutErr := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		scanner := state.Scanner(nil)
		return drain.Consume(reader, scanner.Feed, scanner.Finish)
	})
	var stderrError bool
	stderrErr := raw.Read(predicate.Stderr, func(reader io.Reader) error {
		scanner := &diagnostic.Scanner{}
		return drain.Consume(reader, scanner.Feed, func() { stderrError = scanner.Found() })
	})
	if err := errors.Join(stdoutErr, stderrErr, state.WriteError()); err != nil {
		return taskinterpretation.Interpretation{}, err
	}

	return state.Interpret(&input.Seal, stderrError), nil
}

var _ predicate.Interpreter = fixtureV2{}
