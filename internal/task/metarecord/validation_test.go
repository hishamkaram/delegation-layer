package metarecord

import (
	"bytes"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/internal/specfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func fixtureMeta(t *testing.T) MetaRecord {
	t.Helper()
	record := specfixture.New(t)
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	return MetaRecord{
		SchemaVersion: task.SchemaVersion, RootID: record.RootID, TaskID: record.TaskID, SpecSHA256: taskdigest.ComputeSHA256(data),
		RequestedConfig: record.RequestedConfig, Predicate: predicateref.FixturePredicateRef(),
		EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-local", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("fixture-config"))},
		Containment:     "fixture-local", Approval: "never", ProviderExecutable: "/fixture/protocolfixture", ProviderVersion: "fixture-v1",
		PublisherBuild: "fixture-build", PublisherVersion: "1", CreatedAt: "2026-09-13T00:00:00Z",
		SupervisorConfig: supervisorref.SupervisorRef{ConfigPath: "/fixture/supervisor.json", ConfigDigest: taskdigest.ComputeSHA256([]byte("supervisor-config")), Endpoint: "fixture://supervisor", ObservedVersion: "fixture-v1"},
	}
}

func TestCompleteMetaRecord(t *testing.T) {
	valid := fixtureMeta(t)
	if err := ValidateMetaRecord(&valid); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		mutate func(*MetaRecord)
	}{
		{"effective-digest", func(r *MetaRecord) { r.EffectiveConfig.Digest = "" }},
		{"effective-containment", func(r *MetaRecord) { r.EffectiveConfig.Containment = "" }},
		{"effective-approval", func(r *MetaRecord) { r.EffectiveConfig.Approval = "" }},
		{"containment", func(r *MetaRecord) { r.Containment = "" }},
		{"approval", func(r *MetaRecord) { r.Approval = "" }},
		{"executable", func(r *MetaRecord) { r.ProviderExecutable = "relative" }},
		{"runner-executable", func(r *MetaRecord) { r.RunnerExecutable = "relative" }},
		{"runner-ownership", func(r *MetaRecord) { r.RunnerOwnership = "unknown" }},
		{"blank-provider-version", func(r *MetaRecord) { r.ProviderVersion = " " }},
		{"publisher-build", func(r *MetaRecord) { r.PublisherBuild = "" }},
		{"publisher-version", func(r *MetaRecord) { r.PublisherVersion = "" }},
		{"predicate-digest", func(r *MetaRecord) { r.Predicate.SHA256 = "" }},
		{"predicate-mode", func(r *MetaRecord) { r.Predicate.Mode = "workspace-write" }},
		{"requested-budget", func(r *MetaRecord) { r.RequestedConfig.Budget = "" }},
		{"supervisor-path", func(r *MetaRecord) { r.SupervisorConfig.ConfigPath = "relative" }},
		{"supervisor-daemon-path", func(r *MetaRecord) { r.SupervisorConfig.DaemonExecutable = "relative" }},
		{"supervisor-daemon-digest", func(r *MetaRecord) { r.SupervisorConfig.DaemonSHA256 = "invalid" }},
		{"supervisor-endpoint", func(r *MetaRecord) { r.SupervisorConfig.Endpoint = "" }},
		{"supervisor-digest", func(r *MetaRecord) { r.SupervisorConfig.ConfigDigest = "" }},
		{"supervisor-version", func(r *MetaRecord) { r.SupervisorConfig.ObservedVersion = "" }},
		{"timestamp", func(r *MetaRecord) { r.CreatedAt = "yesterday" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := valid
			tc.mutate(&r)
			if err := ValidateMetaRecord(&r); err == nil {
				t.Fatal("incomplete meta accepted")
			}
		})
	}
}

func TestStrictSemanticAliasesAndNestedNull(t *testing.T) {
	cases := []string{
		`{"schema_version":999,"\u017fchema_version":1}`,
		`{"outer":{"sha256":"a","\u017fha256":"b"}}`,
		`{"key":1,"\u212Aey":2}`,
	}
	for _, data := range cases {
		if err := controlrecord.ValidateJSONStructure([]byte(data)); !errors.Is(err, controlrecord.ErrDuplicateKey) {
			t.Fatalf("alias accepted %s: %v", data, err)
		}
	}
	var root rootrecord.RootRecord
	if err := controlrecord.DecodeStrict([]byte(`{"\u017fchema_version":1,"root_id":"11111111111111111111111111111111","created_at":"2026-09-13T00:00:00Z"}`), &root); err == nil {
		t.Fatal("noncanonical single alias accepted")
	}
	meta := fixtureMeta(t)
	data, err := controlrecord.MarshalCanonical(meta)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte(`"containment":"fixture-local"`), []byte(`"containment":null`), 1)
	if err := controlrecord.DecodeStrict(data, &meta); err == nil {
		t.Fatal("nested required null accepted")
	}
}
