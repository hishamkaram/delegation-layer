package printstream

import (
	"errors"
	"fmt"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	printenv "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/envelope"
	printrecord "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/record"
	printtimeout "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/timeout"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

const recordPrintV1Contract = `{"version":"print-record-v1","base":"1.2.2-auth2","rules":"validate full JSON syntax; select exact unique status,conversation_id,response,error; skip unknown extensions; stream response; optional invalid usage is unavailable; preserve identity,exit,timeout and ERROR predicates"}` + "\n"

const recordPrintV2Contract = `{"version":"print-record-v2","base":"1.2.2-auth3","rules":"validate full JSON syntax; select exact unique status,conversation_id,response,error; skip unknown extensions; stream response; optional invalid usage is unavailable; exact authentication envelope is authentication-unavailable without retaining native error text; stderr never classifies authentication; preserve identity,exit,timeout and other ERROR predicates"}` + "\n"

type recordPrintInterpreter struct {
	mode            string
	current         bool
	disableRecovery bool
}

// NewRecordPrintInterpreter selects bounded evidence views for new tasks.
func NewRecordPrintInterpreter(mode string) predicate.Interpreter {
	return recordPrintInterpreter{mode: mode, current: true}
}

func NewHistoricalRecordPrintInterpreter(mode string) predicate.Interpreter {
	return recordPrintInterpreter{mode: mode, disableRecovery: true}
}

func (v recordPrintInterpreter) Reference() predicateref.PredicateRef {
	contract, version := recordPrintV2Contract, "print-record-v2"
	if !v.current {
		contract, version = recordPrintV1Contract, "print-record-v1"
	}
	return predicateref.PredicateRef{Adapter: config.ProviderAntigravityPrint, Mode: v.mode, Version: version, SHA256: taskdigest.ComputeSHA256([]byte(contract))}
}

func (v recordPrintInterpreter) Evaluate(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if !input.Seal.Predicate.Equal(v.Reference()) {
		return taskinterpretation.Interpretation{}, fmt.Errorf("%w: antigravity predicate reference mismatch", taskfault.ErrIdentityMismatch)
	}
	return v.evaluate(input, raw, out)
}

func (v recordPrintInterpreter) evaluate(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if err := exitrecord.ValidateProviderExitRecord(&input.Seal); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if raw == nil || out == nil {
		return taskinterpretation.Interpretation{}, errors.New("nil antigravity evidence or answer sink")
	}
	var stdout printenv.Result
	var warnings []outputdiagnostic.OutputDiagnostic
	readErr := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		document, err := providerjson.Document(reader)
		if err != nil {
			return err
		}
		env, response, diagnostics, semantic := printrecord.Decode(document)
		warnings = diagnostics
		stdout.Envelope, stdout.Semantic = env, semantic
		if semantic == nil {
			return response.CopyString(out)
		}
		var fieldError *fieldfault.FieldError
		if errors.As(semantic, &fieldError) {
			return nil
		}
		return semantic
	})
	var timeout bool
	stderrErr := raw.Read(predicate.Stderr, func(reader io.Reader) error { var err error; timeout, err = printtimeout.Scan(reader); return err })
	if err := errors.Join(readErr, stderrErr); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	result := interpretEnvelopeWithOptions(input, stdout, timeout, true, v.current)
	if result.Verdict == task.VerdictRejected {
		result.Diagnostics = append(result.Diagnostics, recordDiagnostic(stdout.Semantic, result.Refusal))
	}
	result.Diagnostics = append(result.Diagnostics, warnings...)
	return result, nil
}

func (v recordPrintInterpreter) Target() predicateref.PredicateRef { return v.Reference() }
func (v recordPrintInterpreter) CanRecover(source predicateref.PredicateRef) bool {
	if v.disableRecovery {
		return false
	}
	if !v.current {
		return source.Equal(NewHistoricalCurrentPrintInterpreterForMode(v.mode).Reference()) || v.mode == config.ModeWorkspaceWrite && source.Equal(NewPrintInterpreter().Reference())
	}
	if source.Equal(NewCurrentPrintInterpreterForMode(v.mode).Reference()) || source.Equal(NewHistoricalCurrentPrintInterpreterForMode(v.mode).Reference()) {
		return true
	}
	return v.mode == config.ModeWorkspaceWrite && source.Equal(NewPrintInterpreter().Reference())
}

func (v recordPrintInterpreter) Recover(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if !v.CanRecover(input.Seal.Predicate) {
		return taskinterpretation.Interpretation{}, task.ErrIncompatiblePredicate
	}
	return v.evaluate(input, raw, out)
}

func recordDiagnostic(parseErr error, refusal string) outputdiagnostic.OutputDiagnostic {
	diagnostic := outputdiagnostic.OutputDiagnostic{Code: "provider_output_rejected", Message: "Provider output did not satisfy the recorded completion contract.", Event: 1}
	var fieldError *fieldfault.FieldError
	if errors.As(parseErr, &fieldError) {
		diagnostic.Code = fieldError.Code
		diagnostic.Field = fieldError.Field
		diagnostic.Offset = fieldError.Offset
		return diagnostic
	}
	switch refusal {
	case refusalAuthenticationUnavailable:
		diagnostic.Code = refusalAuthenticationUnavailable
		diagnostic.Message = "Provider authentication was unavailable."
	case refusalIdentityMismatch:
		diagnostic.Code = "identity_mismatch"
		diagnostic.Message = "Provider conversation identity did not match the task."
	case refusalIncompleteOutput:
		diagnostic.Code = "incomplete_output"
		diagnostic.Message = "Provider output did not contain a complete nonblank answer."
	case refusalInvalidOutput:
		diagnostic.Code = "invalid_output"
		diagnostic.Message = "Provider output contained invalid completion metadata."
	}
	return diagnostic
}
