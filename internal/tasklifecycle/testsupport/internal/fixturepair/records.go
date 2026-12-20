package fixturepair

import (
	"time"

	pueuefixture "github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Paths names the inert executable and supervisor locations a
// fixture task records. They are never launched or created.
type Paths struct {
	Provider string
	Client   string
	Endpoint string
	Config   string
}

// Records derives the one valid fixture request/binding pair for
// brief, so every fixture constructor shares one source for record data.
func Records(rootID, id, cwd string, brief []byte, prior *taskspec.PriorSession, paths Paths) (*taskspec.TaskRecord, *taskmeta.MetaRecord) {
	requested := taskrequest.TaskConfig{Permission: "read-only", Budget: "1m0s"}
	digest := taskdigest.ComputeSHA256([]byte("app-test"))
	req := &taskspec.TaskRecord{SchemaVersion: task.SchemaVersion, RootID: rootID, TaskID: id, Provider: "fixture:test", Mode: "read-only", CanonicalCwd: cwd, RequestedConfig: requested, BudgetNanos: int64(time.Minute), PriorSession: prior, BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief))}
	meta := &taskmeta.MetaRecord{SchemaVersion: task.SchemaVersion, RootID: rootID, TaskID: id, RequestedConfig: requested, EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: digest}, Containment: "fixture-only", Approval: "never", ProviderExecutable: paths.Provider, ProviderVersion: "fixture-v2", PublisherBuild: "app-test", PublisherVersion: "app-test", Predicate: predicateref.FixturePredicateRef(), SupervisorConfig: supervisorref.SupervisorRef{ClientExecutable: paths.Client, ClientSHA256: digest, ResolvedConfigSHA256: digest, ConfigPath: paths.Config, ConfigDigest: digest, Endpoint: paths.Endpoint, ObservedVersion: pueuefixture.FixtureVersion}, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	return req, meta
}
