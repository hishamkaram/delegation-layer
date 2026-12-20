package contract

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	schedulehookcontract "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/hook"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract/internal/testsupport/contractfixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract/internal/testsupport/selectionfixture"
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/task/reviewtarget"
)

// goldenDefinitionSHA256 pins the canonical digest record of testDefinition. It
// was computed independently from the hand-written canonical JSON record.
const goldenDefinitionSHA256 = "b867de55e07d8b98e0cd1f8daf741be70e3d8f1d232b0ff77c59fb5c4758252b"

func TestValidateDefinitionBoundsEveryImmutableField(t *testing.T) {
	cases := map[string]func(*Definition){
		"empty brief":                func(d *Definition) { d.Brief = nil },
		"brief over limit":           func(d *Definition) { d.Brief = make([]byte, task.MaxBriefSize+1) },
		"uppercase schedule id":      func(d *Definition) { d.ScheduleID = strings.ToUpper(contractfixture.ScheduleID) },
		"short schedule id":          func(d *Definition) { d.ScheduleID = contractfixture.ScheduleID[:31] },
		"local created_at":           func(d *Definition) { d.CreatedAt = time.Unix(1_000, 0) },
		"zero created_at":            func(d *Definition) { d.CreatedAt = time.Time{} },
		"empty cron":                 func(d *Definition) { d.Cron = "" },
		"long cron":                  func(d *Definition) { d.Cron = strings.Repeat("*", MaxOpaqueTextBytes+1) },
		"control in cron":            func(d *Definition) { d.Cron = "0 9 * * *\n" },
		"invalid utf8 timezone":      func(d *Definition) { d.Timezone = "Europe/\xff" },
		"control in timezone":        func(d *Definition) { d.Timezone = "UTC\u0085" },
		"invalid request selection":  func(d *Definition) { d.Request.Auto = true },
		"interactive request config": func(d *Definition) { d.Request.Config.Interactive = true },
	}
	for name, mutate := range cases {
		definition := testDefinition()
		mutate(&definition)
		if err := ValidateDefinition(definition); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	bounded := testDefinition()
	bounded.Brief = make([]byte, task.MaxBriefSize)
	bounded.Cron = strings.Repeat("é", MaxOpaqueTextBytes/2)
	if err := ValidateDefinition(bounded); err != nil {
		t.Fatalf("definition at every bound rejected: %v", err)
	}
	if err := ValidateDefinition(testDefinition()); err != nil {
		t.Fatalf("valid definition rejected: %v", err)
	}
}

func TestDefinitionDigestBindsEveryImmutableField(t *testing.T) {
	base, err := DefinitionDigests(testDefinition())
	if err != nil {
		t.Fatalf("digest: %v", err)
	}
	if base.BriefSHA256 != taskdigest.ComputeSHA256(testDefinition().Brief) {
		t.Fatalf("brief digest %s is not the brief's SHA-256", base.BriefSHA256)
	}
	if base.DefinitionSHA256 != goldenDefinitionSHA256 {
		t.Fatalf("definition digest changed to %s; stored digests would no longer verify", base.DefinitionSHA256)
	}
	changes := map[string]func(*Definition){
		"schedule id": func(d *Definition) { d.ScheduleID = strings.Repeat("a", 32) },
		"created_at":  func(d *Definition) { d.CreatedAt = d.CreatedAt.Add(time.Nanosecond) },
		"cron":        func(d *Definition) { d.Cron = "0 10 * * 1-5" },
		"timezone":    func(d *Definition) { d.Timezone = "UTC" },
		"provider":    func(d *Definition) { d.Request.Provider = "claude:print" },
		"cwd":         func(d *Definition) { d.Request.CanonicalCwd = "/work/other" },
		"model":       func(d *Definition) { d.Request.Config.Model = "other" },
		"review target value": func(d *Definition) {
			d.Request.Config.ReviewTarget = &reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetBase, Value: "dev"}
		},
		"brief": func(d *Definition) { d.Brief = []byte("summarize closed issues") },
	}
	for name, mutate := range changes {
		definition := testDefinition()
		mutate(&definition)
		changed, err := DefinitionDigests(definition)
		if err != nil || changed.DefinitionSHA256 == base.DefinitionSHA256 {
			t.Errorf("%s: digest %s err=%v did not change", name, changed.DefinitionSHA256, err)
		}
	}
}

func TestDefinitionDigestExcludesMutableStateAndCursor(t *testing.T) {
	schedule, err := InitialSchedule(testDefinition())
	if err != nil {
		t.Fatalf("initial schedule: %v", err)
	}
	before, err := DefinitionDigests(schedule.Definition)
	if err != nil {
		t.Fatalf("digest: %v", err)
	}
	schedule.State = StateDeleted
	schedule.Cursor = schedule.Cursor.Add(time.Hour)
	if validationErr := ValidateSchedule(schedule); validationErr != nil {
		t.Fatalf("advanced schedule rejected: %v", validationErr)
	}
	after, err := DefinitionDigests(schedule.Definition)
	if err != nil || after != before {
		t.Fatalf("state or cursor changed digests: %+v -> %+v err=%v", before, after, err)
	}
}

func TestVerifyDefinitionDigestsReportsTamperingAsInvariantFault(t *testing.T) {
	definition := testDefinition()
	stored, err := DefinitionDigests(definition)
	if err != nil {
		t.Fatalf("digest: %v", err)
	}
	if err := VerifyDefinitionDigests(definition, stored); err != nil {
		t.Fatalf("matching digests rejected: %v", err)
	}
	tampered := definition.Clone()
	tampered.Brief[0] ^= 1
	wrongDefinition := Digests{BriefSHA256: stored.BriefSHA256, DefinitionSHA256: contractfixture.DigestOf('0')}
	for name, check := range map[string]error{
		"tampered brief":            VerifyDefinitionDigests(tampered, stored),
		"wrong definition digest":   VerifyDefinitionDigests(definition, wrongDefinition),
		"wrong brief digest":        VerifyDefinitionDigests(definition, Digests{BriefSHA256: contractfixture.DigestOf('0'), DefinitionSHA256: stored.DefinitionSHA256}),
		"empty stored brief digest": VerifyDefinitionDigests(definition, Digests{DefinitionSHA256: stored.DefinitionSHA256}),
	} {
		if !errors.Is(check, task.ErrInvariantFault) {
			t.Errorf("%s: err=%v, want ErrInvariantFault", name, check)
		}
	}
	if _, err := HeaderSHA256(definition.DefinitionHeader, "ABC"); err == nil {
		t.Fatal("malformed brief digest accepted")
	}
}

func TestRequestRejectsInvalidSuppliedOptions(t *testing.T) {
	cases := []struct {
		name   string
		config taskrequest.TaskConfig
		is     error
	}{
		{name: "unknown permission", config: taskrequest.TaskConfig{Permission: "admin"}, is: policy.ErrInvalidMode},
		{name: "unparsable budget", config: taskrequest.TaskConfig{Budget: "soon"}, is: policy.ErrInvalidBudget},
		{name: "nonpositive budget", config: taskrequest.TaskConfig{Budget: "0s"}, is: policy.ErrInvalidBudget},
		{name: "unparsable native timeout", config: taskrequest.TaskConfig{NativeTimeout: "later"}},
		{name: "nonpositive native timeout", config: taskrequest.TaskConfig{NativeTimeout: "-1m"}},
		{name: "native timeout over budget", config: taskrequest.TaskConfig{Budget: "30m", NativeTimeout: "31m"}},
		{name: "padded model", config: taskrequest.TaskConfig{Model: " gpt"}},
		{name: "model with NUL", config: taskrequest.TaskConfig{Model: "gpt\x00"}},
		{name: "padded effort", config: taskrequest.TaskConfig{Effort: "high\n"}},
		{name: "unknown review target", config: taskrequest.TaskConfig{ReviewTarget: &reviewtarget.ReviewTarget{Kind: "branch", Value: "main"}}},
		{name: "uncommitted target value", config: taskrequest.TaskConfig{ReviewTarget: &reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetUncommitted, Value: "x"}}},
		{name: "empty base target", config: taskrequest.TaskConfig{ReviewTarget: &reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetBase}}},
	}
	for _, testCase := range cases {
		request := selectionfixture.Options(testCase.config)
		_, err := schedulerequest.MarshalRequest(request)
		if err == nil || (testCase.is != nil && !errors.Is(err, testCase.is)) {
			t.Errorf("%s: err=%v, want rejection identifying %v", testCase.name, err, testCase.is)
		}
		definition := testDefinition()
		definition.Request = request
		if err := ValidateDefinition(definition); err == nil {
			t.Errorf("%s: definition accepted", testCase.name)
		}
	}
}

// encoding/json replaces invalid UTF-8 with U+FFFD, so such a value would be
// stored, digested, and later replayed as a different string than supplied.
func TestRequestRejectsStringsThatCanonicalJSONWouldCoerce(t *testing.T) {
	invalid := "\xff"
	cases := map[string]schedulerequest.Request{
		"cwd":    {Auto: true, CanonicalCwd: "/work/" + invalid},
		"model":  selectionfixture.Options(taskrequest.TaskConfig{Model: "gpt" + invalid}),
		"effort": selectionfixture.Options(taskrequest.TaskConfig{Effort: invalid + "high"}),
	}
	for name, request := range cases {
		if encoded, err := schedulerequest.MarshalRequest(request); err == nil {
			t.Errorf("%s: invalid UTF-8 accepted and stored as %q", name, encoded)
		}
		definition := testDefinition()
		definition.Request = request
		if _, err := DefinitionDigests(definition); err == nil {
			t.Errorf("%s: invalid UTF-8 digested", name)
		}
	}
}

func TestDefinitionHookIsClonedAndBoundToDigest(t *testing.T) {
	d := testDefinition()
	d.Hook = &schedulehookcontract.FailureHook{Executable: "/installed/hook", Threshold: 2, Timeout: time.Second}
	before, err := DefinitionDigests(d)
	if err != nil {
		t.Fatal(err)
	}
	copy := d.Clone()
	copy.Hook.Threshold = 3
	if d.Hook.Threshold != 2 {
		t.Fatal("hook clone aliases original")
	}
	after, err := DefinitionDigests(copy)
	if err != nil || before.DefinitionSHA256 == after.DefinitionSHA256 {
		t.Fatal("hook change not bound to definition digest")
	}
}
