package taskpage

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/history"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/historysummary"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/search"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/taskrow"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func Load(ctx context.Context, request ui.PageRequest, catalog *history.Catalog, entry func(history.Row) ui.Entry) (ui.Page, error) {
	page := ui.Page{}
	if catalog == nil {
		page.Summary = "Global history is unavailable. Exact-ID actions remain available; no page-only search is substituted."
		return page, nil
	}
	query, err := search.Parse(request.Search)
	if err != nil {
		return page, err
	}
	query.After = request.After
	result, err := catalog.Query(ctx, query)
	if err != nil {
		return page, err
	}
	page.Next = result.Next
	page.Columns = taskrow.Columns()
	page.Strip, page.Coverage = historysummary.Describe(result.Progress, query.Order)
	identities := make([]history.Identity, len(result.Rows))
	for i, row := range result.Rows {
		identities[i] = row.Identity
	}
	observations, err := catalog.ObserveBatch(ctx, identities)
	if err != nil {
		return page, err
	}
	for i, row := range result.Rows {
		row.Activity = observations[i].Activity
		// A row fault retains its prior evidence; source rebinding or cancelled
		// reads fail the entire page through the catalog's top-level error.
		if observations[i].Err == nil {
			row.Observation = &observations[i].Observation
			row.ObservationFault = ""
		} else {
			row.ObservationFault = "visible passive refresh unavailable; previous evidence retained"
		}
		page.Entries = append(page.Entries, entry(row))
	}
	return page, nil
}
