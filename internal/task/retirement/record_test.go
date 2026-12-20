package retirement

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
)

func validRetirementRecord() TaskRetirementRecord {
	return TaskRetirementRecord{
		SchemaVersion:          task.SchemaVersion,
		RootID:                 strings.Repeat("a", 32),
		TaskID:                 strings.Repeat("b", 32),
		RequestSHA256:          strings.Repeat("1", 64),
		MetaSHA256:             strings.Repeat("2", 64),
		ClosureKind:            "registered-native",
		ClosureReference:       "lifetime/worker-wait.json",
		ClosureReferenceSHA256: strings.Repeat("3", 64),
		Publication:            TaskRetirementCommitted,
		OutcomeEvidenceSHA256:  strings.Repeat("4", 64),
		SessionReleaseSHA256:   strings.Repeat("5", 64),
		Source:                 TaskRetirementSource{Inode: 2, ParentInode: 3},
		ClosedAt:               "2026-12-01T00:00:00Z",
		RetiredAt:              "2026-12-10T00:00:00Z",
	}
}

func TestTaskRetirementRecordAcceptsEachPublication(t *testing.T) {
	cases := map[TaskRetirementPublication]string{
		TaskRetirementCommitted:    strings.Repeat("4", 64),
		TaskRetirementRejected:     strings.Repeat("4", 64),
		TaskRetirementUnpublished:  "",
		TaskRetirementNeverStarted: "",
	}
	for publication, evidence := range cases {
		record := validRetirementRecord()
		record.Publication, record.OutcomeEvidenceSHA256 = publication, evidence
		if err := ValidateTaskRetirementRecord(&record); err != nil {
			t.Fatalf("%s: %v", publication, err)
		}
	}
}

// The longest accepted provider session ID (opencode, 128 bytes) is bound
// through a fixed-size digest, so a record with maximal inodes, the longest
// canonical closure reference, the longest closure kind and nanosecond
// timestamps fits the 1 KiB limit. The storage owner refuses any larger
// encoding.
func TestTaskRetirementRecordFitsItsSizeBound(t *testing.T) {
	binding, err := TaskRetirementSessionReleaseSHA256(TaskRetirementSessionBinding{
		Provider:       "opencode:run",
		ConversationID: "ses_" + strings.Repeat("x", 124),
		EvidenceSHA256: strings.Repeat("5", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	record := validRetirementRecord()
	record.SessionReleaseSHA256 = binding
	record.ClosureReference = "stop/" + strings.Repeat("c", 32) + ".request.json"
	record.ClosureKind = "unregistered-recovered"
	record.Source = TaskRetirementSource{Inode: ^uint64(0), ParentInode: ^uint64(0)}
	record.ClosedAt, record.RetiredAt = "2026-12-01T00:00:00.123456789Z", "2026-12-10T00:00:00.123456789Z"
	if err = ValidateTaskRetirementRecord(&record); err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > MaxTaskRetirementRecordSize {
		t.Fatalf("encoded record is %d bytes, limit %d", len(data), MaxTaskRetirementRecordSize)
	}
}

// The binding digest distinguishes each bound value and rejects an invalid
// binding instead of hashing it.
func TestTaskRetirementSessionBindingBindsEachValue(t *testing.T) {
	base := TaskRetirementSessionBinding{Provider: "opencode:run", ConversationID: "ses_conversation", EvidenceSHA256: strings.Repeat("5", 64)}
	want, err := TaskRetirementSessionReleaseSHA256(base)
	if err != nil {
		t.Fatal(err)
	}
	changes := map[string]func(*TaskRetirementSessionBinding){
		"provider":     func(b *TaskRetirementSessionBinding) { b.Provider = "codex:exec" },
		"conversation": func(b *TaskRetirementSessionBinding) { b.ConversationID = "ses_other" },
		"evidence":     func(b *TaskRetirementSessionBinding) { b.EvidenceSHA256 = strings.Repeat("6", 64) },
	}
	for name, change := range changes {
		binding := base
		change(&binding)
		got, err := TaskRetirementSessionReleaseSHA256(binding)
		if err != nil || got == want {
			t.Fatalf("%s change: digest %s, err %v", name, got, err)
		}
	}
	invalid := map[string]TaskRetirementSessionBinding{
		"provider":     {Provider: "unknown", ConversationID: base.ConversationID, EvidenceSHA256: base.EvidenceSHA256},
		"conversation": {Provider: base.Provider, ConversationID: " ", EvidenceSHA256: base.EvidenceSHA256},
		"evidence":     {Provider: base.Provider, ConversationID: base.ConversationID, EvidenceSHA256: "x"},
	}
	for name, binding := range invalid {
		if _, err := TaskRetirementSessionReleaseSHA256(binding); err == nil {
			t.Fatalf("invalid %s binding accepted", name)
		}
	}
}

func TestTaskRetirementRecordRejectsInconsistentFields(t *testing.T) {
	cases := map[string]func(*TaskRetirementRecord){
		"schema":                  func(r *TaskRetirementRecord) { r.SchemaVersion = task.SchemaVersion + 1 },
		"root":                    func(r *TaskRetirementRecord) { r.RootID = "root" },
		"request digest":          func(r *TaskRetirementRecord) { r.RequestSHA256 = "" },
		"closure kind":            func(r *TaskRetirementRecord) { r.ClosureKind = "Native!" },
		"escaping reference":      func(r *TaskRetirementRecord) { r.ClosureReference = "../outcome.json" },
		"absolute reference":      func(r *TaskRetirementRecord) { r.ClosureReference = "/tmp/outcome.json" },
		"unknown publication":     func(r *TaskRetirementRecord) { r.Publication = "sealed" },
		"published without proof": func(r *TaskRetirementRecord) { r.OutcomeEvidenceSHA256 = "" },
		"unpublished with proof":  func(r *TaskRetirementRecord) { r.Publication = TaskRetirementUnpublished },
		"session release digest":  func(r *TaskRetirementRecord) { r.SessionReleaseSHA256 = "x" },
		"source inode":            func(r *TaskRetirementRecord) { r.Source.Inode = 0 },
		"retired before closure":  func(r *TaskRetirementRecord) { r.RetiredAt = "2026-11-01T00:00:00Z" },
		"closed at":               func(r *TaskRetirementRecord) { r.ClosedAt = "yesterday" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			record := validRetirementRecord()
			change(&record)
			if err := ValidateTaskRetirementRecord(&record); err == nil {
				t.Fatal("invalid retirement record accepted")
			}
		})
	}
}

// Device numbers are not part of the schema: a record carrying one is not a
// valid retirement record.
func TestTaskRetirementRecordRejectsDeviceIdentity(t *testing.T) {
	data, err := controlrecord.MarshalCanonical(validRetirementRecord())
	if err != nil {
		t.Fatal(err)
	}
	withDevice := strings.Replace(string(data), `"inode":2`, `"device":1,"inode":2`, 1)
	if withDevice == string(data) {
		t.Fatal("fixture did not add a device field")
	}
	var record TaskRetirementRecord
	if err = controlrecord.DecodeStrict([]byte(withDevice), &record); err == nil {
		t.Fatal("record with a device identity decoded")
	}
}

// Retention is an independent known root feature; unknown features still fail.
func TestRootRecordAcceptsTaskRetentionFeature(t *testing.T) {
	root := rootrecord.RootRecord{SchemaVersion: task.SchemaVersion, RootID: strings.Repeat("a", 32), CreatedAt: "2026-09-13T00:00:00Z", RequiredFeatures: []string{rootfeature.TaskRetentionFeature}}
	if err := rootrecord.ValidateRootRecord(&root); err != nil {
		t.Fatal(err)
	}
	root.RequiredFeatures = append(root.RequiredFeatures, "task-retention-v2")
	if err := rootrecord.ValidateRootRecord(&root); !errors.Is(err, taskfault.ErrUnsupportedSchema) {
		t.Fatalf("unknown feature = %v, want %v", err, taskfault.ErrUnsupportedSchema)
	}
}
