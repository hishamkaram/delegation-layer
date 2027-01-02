package taskfield

import (
	"strconv"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uifield "github.com/hishamkaram/delegation-layer/internal/tui/ui/field"
)

func Boolean(label, hint string, value bool, apply func(*app.Arguments, bool)) ui.Field {
	return ui.Field{Label: label, Hint: hint, Value: strconv.FormatBool(value), Apply: func(a *app.Arguments, text string) error {
		parsed, err := strconv.ParseBool(text)
		if err != nil {
			return err
		}
		apply(a, parsed)
		return nil
	}}
}

// OptionalBoolean starts blank. Blank makes no choice, so the request keeps
// what its owner decides.
func OptionalBoolean(label, hint string, apply func(*app.Arguments, bool)) ui.Field {
	field := Boolean(label, hint, false, apply)
	choose := field.Apply
	field.Value = ""
	field.Apply = func(a *app.Arguments, text string) error {
		if text == "" {
			return nil
		}
		return choose(a, text)
	}
	return field
}

func Duration(label string, value time.Duration, apply func(*app.Arguments, time.Duration)) ui.Field {
	return ui.Field{Label: label, Hint: "finite duration; owner validates supported limits", Value: value.String(), Apply: func(a *app.Arguments, text string) error {
		parsed, err := time.ParseDuration(text)
		if err != nil {
			return err
		}
		apply(a, parsed)
		return nil
	}}
}

func Brief() []ui.Field {
	return []ui.Field{
		uifield.Text("Brief file", "existing file; choose this or inline text", "", func(a *app.Arguments, value string) { a.Brief = value }),
		{Label: "Brief text", Hint: "choose inline text or a file; leave both blank only to reuse a continuation brief", Multiline: true, Apply: func(a *app.Arguments, value string) error {
			if value != "" {
				a.BriefBytes = []byte(value)
			}
			return nil
		}},
	}
}

func Advanced(fields ...ui.Field) []ui.Field {
	for i := range fields {
		fields[i].Advanced = true
	}
	return fields
}

func TaskID() ui.Field {
	return uifield.Text("Task ID", "exact local ID or origin-recorded remote:ID", "", func(a *app.Arguments, s string) { a.TaskID = strings.TrimSpace(s) })
}

func ExactID(action ui.Action, id string) ui.Action {
	if id == "" {
		action.Label += " by ID"
		action.Fields = append([]ui.Field{TaskID()}, action.Fields...)
	}
	return action
}

func ResourceGuards(defaults app.Arguments) []ui.Field {
	return []ui.Field{
		Boolean("CPU guard", "on by default; false disables for this admission only", !defaults.ResourceGuards.DisableCPU, func(a *app.Arguments, b bool) { a.ResourceGuards.DisableCPU = !b }),
		Boolean("Memory guard", "on by default; false disables for this admission only", !defaults.ResourceGuards.DisableMemory, func(a *app.Arguments, b bool) { a.ResourceGuards.DisableMemory = !b }),
	}
}
