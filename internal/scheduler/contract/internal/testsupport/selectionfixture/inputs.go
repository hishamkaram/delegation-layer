package selectionfixture

import (
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/task/reviewtarget"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
)

func Legacy() schedulerequest.Request {
	return schedulerequest.Request{
		Provider:     "codex:exec",
		CanonicalCwd: "/work/repository",
		Config: taskrequest.TaskConfig{
			Model:        "gpt",
			Permission:   "read-only",
			ReviewTarget: &reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetBase, Value: "main"},
		},
	}
}

func Options(config taskrequest.TaskConfig) schedulerequest.Request {
	return schedulerequest.Request{Auto: true, CanonicalCwd: "/work", Config: config}
}

func Team() schedulerequest.Request {
	return schedulerequest.Request{
		CanonicalCwd: "/work/repository",
		Config:       taskrequest.TaskConfig{Model: "vendor/exact-model", ReviewTarget: &reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetBase, Value: "main"}},
		Team: &taskteam.TeamTarget{
			Team:     taskteam.TeamReference{Scope: "project", TeamID: "review-team", Project: &taskteam.TeamProject{Kind: "git", Path: "/work/repository/.git"}},
			MemberID: "primary", CatalogID: "0123456789abcdef0123456789abcdef",
		},
	}
}
