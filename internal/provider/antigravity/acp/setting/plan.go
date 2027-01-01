// Package setting chooses the session options an interactive Antigravity task
// needs and decides whether Antigravity took them. agy acp has no launch flags
// for them, and it opens every session with its own defaults.
package setting

import (
	"errors"
	"fmt"

	acpwire "github.com/hishamkaram/delegation-layer/internal/provider/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/nativemode"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
)

// levelOption is Antigravity's option for the effort of the current model.
const levelOption = "thought_level"

// ErrRefused reports an option that Antigravity did not take as requested.
var ErrRefused = errors.New("requested session option was not taken")

// ErrTwoEfforts reports a model ID that names another effort than the request.
var ErrTwoEfforts = errors.New("the model ID names another effort than the one requested")

// Option is one option to set.
type Option struct{ ID, Value string }

// Name is what a requester calls the option.
func (o Option) Name() string {
	if o.ID == levelOption {
		return "effort"
	}
	return o.ID
}

// Plan sets the mode, then an explicit model, then an explicit effort, because
// setting a model resets the effort. Values go to Antigravity unchanged.
type Plan struct {
	options []Option
	applied int
	effort  string
	// model is what Antigravity calls the requested model.
	model string
}

// NewPlan returns the options for a request.
func NewPlan(requested taskrequest.TaskConfig) *Plan {
	plan := &Plan{options: []Option{{ID: acpwire.ConfigMode, Value: nativemode.ForPermission(requested.Permission)}}}
	if requested.Model != "" {
		plan.options = append(plan.options, Option{ID: acpwire.ConfigModel, Value: requested.Model})
	}
	if nativemode.ExplicitEffort(requested.Effort) {
		plan.effort = requested.Effort
		plan.options = append(plan.options, Option{ID: levelOption, Value: requested.Effort})
	}
	return plan
}

// Next returns the option to set, or false when all of them are confirmed.
func (p *Plan) Next() (Option, bool) {
	if p.applied == len(p.options) {
		return Option{}, false
	}
	return p.options[p.applied], true
}

// Confirm checks the reply to the option that Next returned. Antigravity lists
// every option in it, so a later option cannot silently change an earlier one.
func (p *Plan) Confirm(result providerjson.Value) error {
	current, err := read(result)
	if err != nil {
		return err
	}
	set := p.options[p.applied]
	switch set.ID {
	case acpwire.ConfigModel:
		if err = p.confirmModel(set.Value, current); err != nil {
			return err
		}
	case levelOption:
		if current[levelOption] != set.Value {
			return fmt.Errorf("%w: %s", ErrRefused, set.Name())
		}
	}
	if current[acpwire.ConfigMode] != p.options[0].Value {
		return fmt.Errorf("%w: mode", ErrRefused)
	}
	if p.model != "" && current[acpwire.ConfigModel] != p.model {
		return fmt.Errorf("%w: model", ErrRefused)
	}
	p.applied++
	return nil
}

// confirmModel keeps the name Antigravity reports for the requested model. It
// refuses an unknown model itself, and it takes aliases that Delegate does not
// know, so the two names can differ. A model ID can also name an effort. Print
// mode refuses such an ID together with another effort, and ACP would silently
// prefer one of them.
func (p *Plan) confirmModel(requested string, current map[string]string) error {
	p.model = current[acpwire.ConfigModel]
	if p.model == "" {
		return fmt.Errorf("%w: model", ErrRefused)
	}
	level := current[levelOption]
	if p.effort != "" && level != "" && level != p.effort && requested == p.model+"-"+level {
		return ErrTwoEfforts
	}
	return nil
}

func read(result providerjson.Value) (map[string]string, error) {
	fields, err := result.Object("configOptions")
	if err != nil {
		return nil, fmt.Errorf("%w: set_config_option result: %w", acpwire.ErrProtocol, err)
	}
	options, ok := fields["configOptions"]
	if !ok {
		return nil, fmt.Errorf("%w: set_config_option result has no configOptions", acpwire.ErrProtocol)
	}
	current := map[string]string{}
	err = options.Array(func(option providerjson.Value) error {
		values, optionErr := option.Object("id", "currentValue")
		if optionErr != nil {
			return fmt.Errorf("%w: config option: %w", acpwire.ErrProtocol, optionErr)
		}
		id, optionErr := acpwire.RequiredString(values, "id", acpwire.MaxControlBytes)
		if optionErr != nil {
			return optionErr
		}
		if id != acpwire.ConfigMode && id != acpwire.ConfigModel && id != levelOption {
			return nil
		}
		if _, repeated := current[id]; repeated {
			return fmt.Errorf("%w: config option %q is reported twice", acpwire.ErrProtocol, id)
		}
		current[id], optionErr = acpwire.RequiredString(values, "currentValue", acpwire.MaxControlBytes)
		return optionErr
	})
	return current, err
}
