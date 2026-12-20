package field

import (
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func Text(label, hint, value string, apply func(*app.Arguments, string)) ui.Field {
	return ui.Field{Label: label, Hint: hint, Value: value, Apply: func(a *app.Arguments, value string) error { apply(a, value); return nil }}
}

func Integer(label, hint string, value int64, apply func(*app.Arguments, int64)) ui.Field {
	return ui.Field{Label: label, Hint: hint, Value: strconv.FormatInt(value, 10), Apply: func(a *app.Arguments, text string) error {
		parsed, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return err
		}
		apply(a, parsed)
		return nil
	}}
}
