package commandenv

import (
	"context"
	"errors"
	"slices"
)

// Prepare preserves raw non-reserved entries, including native
// duplicate-variable semantics. This port adds no environment validation policy.
// A configured transformer requires an explicit selection: nil still means
// unresolved native inheritance, whereas a nonnil empty slice selects no entries.
func Prepare(ctx context.Context, selected []string, prepare func(context.Context, []string) ([]string, error)) ([]string, error) {
	if prepare == nil {
		return selected, nil
	}
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if selected == nil {
		return nil, errors.New("launch environment preparation requires resolved inheritance")
	}
	prepared, err := prepare(ctx, slices.Clone(selected))
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if prepared == nil {
		return nil, errors.New("launch environment preparation returned no explicit environment")
	}
	return slices.Clone(prepared), nil
}
