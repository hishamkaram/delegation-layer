// Package elicitation translates ACP form questions for providers that speak
// ACP. It knows no provider and frames no JSON-RPC: a provider package owns its
// requests, sessions and transport.
package elicitation

import (
	"errors"
	"fmt"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/selection"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtext"
)

const (
	// Method is the ACP request that asks a question.
	Method = "elicitation/create"

	formMode = "form"
)

var (
	// ErrMode refuses a mode the client did not advertise. ACP answers it with
	// InvalidParams.
	ErrMode = errors.New("ACP question uses a mode this client did not advertise")
	// ErrUnsupported reports a form this package cannot show without guessing.
	// It is answered with Declined.
	ErrUnsupported = errors.New("ACP question has a form this client cannot show")
)

// Capability is the client capability that advertises form questions only.
type Capability struct {
	Form struct{} `json:"form"`
}

// Kind is how a field is answered.
type Kind int

const (
	// Text takes one typed answer.
	Text Kind = iota + 1
	// One takes one of the offered options.
	One
	// Several takes several of the offered options.
	Several
)

// Option is one offered answer. Value is what the provider receives.
type Option struct {
	Value, Label, Description string
}

// Field is one property of a form, in the order the provider listed them.
type Field struct {
	Key, Title, Description string
	Kind                    Kind
	Options                 []Option
	Default                 []string
	Limit                   selection.Limit
	Required                bool
}

// mayBeEmpty reports whether an answer that chooses nothing is valid, although
// the field must be sent. ACP sets no minimum when a list names none.
func (f Field) mayBeEmpty() bool { return f.Kind == Several && f.Limit.Min == 0 }

// Form is one parsed question request. Intro is the text above its fields.
type Form struct {
	Intro  string
	Fields []Field
}

// CheckMode refuses a request in a mode that was not advertised, whatever else
// the request holds. A request without a mode is a form.
func CheckMode(params providerjson.Value) error {
	fields, err := params.Object("mode")
	if err != nil {
		return unreadable(err, ErrUnsupported)
	}
	mode, present := fields["mode"]
	if !present {
		return nil
	}
	name, err := mode.String(len(formMode))
	if err != nil {
		return unreadable(err, ErrMode)
	}
	if name != formMode {
		return ErrMode
	}
	return nil
}

// Parse reads the params of one Method request. Every keyword must be known,
// because an ignored one could make a chosen answer invalid.
func Parse(params providerjson.Value) (Form, error) {
	err := CheckMode(params)
	if err != nil {
		return Form{}, err
	}
	if err = params.ValidateUniqueKeys(); err != nil {
		return Form{}, unreadable(err, ErrUnsupported)
	}
	raw, err := params.Raw(controlrecord.MaxControlRecordSize)
	if err != nil {
		return Form{}, unreadable(err, ErrUnsupported)
	}
	form, err := decode(raw)
	if err != nil {
		return Form{}, unsupported(err)
	}
	for _, field := range form.Fields {
		if err = field.validate(); err != nil {
			return Form{}, unsupported(fmt.Errorf("field %q: %w", field.Key, err))
		}
	}
	if err = form.checkSize(); err != nil {
		return Form{}, unsupported(err)
	}
	return form, nil
}

// checkSize refuses a form that the interaction journal could not hold. The size
// that counts is the saved one, because JSON can escape one byte as six.
func (f Form) checkSize() error {
	saved, err := controlrecord.MarshalCanonical(f.Questions())
	if err != nil {
		return err
	}
	if len(saved) > taskinteraction.MaxQuestionBytes {
		return controlrecord.ErrControlRecordTooBig
	}
	return nil
}

// unreadable refuses a request whose content is at fault. A failure to read it
// says nothing about the question, so it stays an operational error.
func unreadable(err, refusal error) error {
	var field *fieldfault.FieldError
	if errors.As(err, &field) {
		return fmt.Errorf("%w: %w", refusal, err)
	}
	return fmt.Errorf("reading ACP question: %w", err)
}

func unsupported(err error) error { return fmt.Errorf("%w: %w", ErrUnsupported, err) }

func (f Field) validate() error {
	if !recordtext.Nonblank(f.Key) {
		return errors.New("blank name")
	}
	if f.Kind == Text {
		return nil
	}
	if len(f.Options) == 0 {
		return errors.New("no options")
	}
	if err := choice.Validate(f.choices()); err != nil {
		return err
	}
	for _, value := range f.Default {
		if !f.Offers(value) {
			return errors.New("default is not an option")
		}
	}
	return f.Limit.Validate(f.Kind == Several, false, len(f.Options))
}

// Offers reports whether value is one of the field's options.
func (f Field) Offers(value string) bool {
	return slices.ContainsFunc(f.Options, func(option Option) bool { return option.Value == value })
}

func (f Field) choices() []choice.Choice {
	choices := make([]choice.Choice, len(f.Options))
	for index, option := range f.Options {
		choices[index] = choice.Choice{Label: option.Label, Value: option.Value}
	}
	return choices
}
