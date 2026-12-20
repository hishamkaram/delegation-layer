package permission

import (
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/fixturegrant"
)

// Usage binds permission to the actual caller of a resolved object.
// An independent fault mark must be called, not merely referenced.
type Usage struct {
	rules    []Restriction
	byObject map[string]int
	used     map[grant]bool
	fixtures fixturegrant.Use
}

type grant struct {
	index  int
	caller string
}

func NewUsage(rules []Restriction) *Usage {
	usage := &Usage{rules: rules, byObject: map[string]int{}, used: map[grant]bool{}, fixtures: fixturegrant.New()}
	for i, r := range rules {
		for _, obj := range r.Objects {
			usage.byObject[obj] = i
		}
	}
	return usage
}

// Record reports a forbidden reference or records the authorization it used.
func (u *Usage) Record(pkg, caller, key string, deferred bool) (rule, why string, violation bool) {
	i, ok := u.byObject[key]
	if !ok || u.fixtures.Allow(pkg, caller, key) {
		return "", "", false
	}
	r := u.rules[i]
	via, allowed := r.Allows(pkg, caller, deferred)
	if !allowed {
		return r.Rule, r.Why, true
	}
	if r.Rule == "ownership/journal" {
		via = pkg
	}
	u.used[grant{i, via}] = true
	return "", "", false
}

// Stale reports unexercised grants in registry order.
func (u *Usage) Stale(marked func(caller, target string) bool, report func(caller, problem string)) {
	for _, g := range fixturegrant.All() {
		if !u.fixtures[g] {
			report(g.Caller, "stale fixture grant: no reference to "+g.Target)
		}
	}
	for i, r := range u.rules {
		if r.Rule == "ownership/journal" {
			u.staleJournal(i, r, report)
		}
		for _, c := range r.Callers {
			action := "references"
			active := u.used[grant{i, c.Fn}]
			if r.Rule == "proof/independent-mark" {
				action = "calls"
				active = slices.ContainsFunc(r.Objects, func(key string) bool { return marked(c.Fn, key) })
			}
			if !active {
				report(c.Fn, "stale exception: "+action+" none of "+strings.Join(r.Objects, ", "))
			}
		}
	}
}

func (u *Usage) staleJournal(i int, r Restriction, report func(caller, problem string)) {
	for _, owner := range r.Packages {
		if !u.used[grant{i, owner}] {
			report(owner, "stale journal authority: no reference to "+r.Objects[0])
		}
	}
}
