package search

import (
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/history"
)

func Parse(text string) (history.Query, error) {
	query := history.Query{Order: history.OrderCreated}
	var terms []string
	seen := map[string]bool{}
	for _, word := range strings.Fields(text) {
		key, value, found := strings.Cut(word, ":")
		if !found {
			terms = append(terms, word)
			continue
		}
		var target *string
		switch key {
		case "admission":
			target = &query.Admission
		case "liveness":
			target = &query.Liveness
		case "publication":
			target = &query.Publication
		case "status":
			target = &query.Status
		case "order":
			if seen[key] || (value != string(history.OrderCreated) && value != string(history.OrderObserved)) {
				return query, fmt.Errorf("order requires one value: created or observed")
			}
			seen[key] = true
			query.Order = history.Order(value)
			continue
		default:
			terms = append(terms, word)
			continue
		}
		if value == "" || seen[key] {
			return query, fmt.Errorf("filter %s requires one nonempty value", key)
		}
		seen[key], *target = true, value
	}
	query.Search = strings.Join(terms, " ")
	if len(seen) == 0 {
		query.Search = text
	}
	return query, nil
}
