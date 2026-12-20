package startup_test

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func TestStartupIntentObservationNeverRenewsDeadline(t *testing.T) {
	intent := startupfixture.StartupIntentFixture(t)
	before := intent
	for _, test := range []struct {
		timestamp string
		expired   bool
	}{
		{"2026-11-03T00:00:29.999999999Z", false},
		{"2026-11-03T00:00:30Z", true},
		{"2026-11-03T00:30:00Z", true},
	} {
		now, err := time.Parse(time.RFC3339Nano, test.timestamp)
		if err != nil {
			t.Fatal(err)
		}
		expired, err := intent.Expired(now)
		if err != nil || expired != test.expired || intent != before {
			t.Fatalf("deadline observation: expired=%v err=%v changed=%v", expired, err, intent != before)
		}
	}
}

func TestStartupInputIdentityExcludesAttemptDeadline(t *testing.T) {
	first := startupfixture.StartupIntentFixture(t)
	second := first
	second.Deadline = "2026-11-03T00:00:31Z"
	if err := second.Validate(); err != nil {
		t.Fatal(err)
	}
	if first.InputsSHA256 != second.InputsSHA256 {
		t.Fatal("equivalent target inputs changed with attempt deadline")
	}
	firstDigest, err := first.Digest()
	if err != nil {
		t.Fatal(err)
	}
	secondDigest, err := second.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if firstDigest == secondDigest {
		t.Fatal("immutable attempt digest lost its original deadline")
	}
	second.Inputs.Artifacts.Runner = filepath.Join(first.Inputs.Root, "other-runner")
	if err = second.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("changed inputs accepted under original digest: %v", err)
	}
}

func TestStartupInputBindsTargetDirectory(t *testing.T) {
	intent := startupfixture.StartupIntentFixture(t)
	for _, changeDevice := range []bool{false, true} {
		replacement := intent.Inputs
		if changeDevice {
			replacement.RootDevice++
		} else {
			replacement.RootInode++
		}
		digest, err := replacement.Digest()
		if err != nil {
			t.Fatal(err)
		}
		if digest == intent.InputsSHA256 {
			t.Fatal("cloned root metadata hid native directory replacement")
		}
	}
}

func TestStartupIntentRejectsInvalidRecords(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*infrastartup.StartupIntent)
	}{
		{"protocol", func(i *infrastartup.StartupIntent) { i.Protocol++ }},
		{"sequence", func(i *infrastartup.StartupIntent) { i.Sequence = 0 }},
		{"epoch", func(i *infrastartup.StartupIntent) { i.Epoch = "invalid" }},
		{"root", func(i *infrastartup.StartupIntent) { i.Inputs.RootID = "invalid" }},
		{"inode", func(i *infrastartup.StartupIntent) { i.Inputs.RootInode = 0 }},
		{"boot", func(i *infrastartup.StartupIntent) { i.Inputs.BootID = "unknown" }},
		{"kind", func(i *infrastartup.StartupIntent) { i.Inputs.Kind = "unknown" }},
		{"artifact", func(i *infrastartup.StartupIntent) { i.Inputs.Artifacts.Runner = "relative" }},
		{"launch-context", func(i *infrastartup.StartupIntent) { i.Inputs.Context.SHA256 = "invalid" }},
		{"digest", func(i *infrastartup.StartupIntent) { i.InputsSHA256 = strings.Repeat("f", 64) }},
		{"deadline", func(i *infrastartup.StartupIntent) { i.Deadline = i.AcceptedAt }},
		{"time-zone", func(i *infrastartup.StartupIntent) { i.Deadline = "2026-11-03T01:00:30+01:00" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			intent := startupfixture.StartupIntentFixture(t)
			test.mutate(&intent)
			if err := intent.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
				t.Fatalf("invalid record accepted: %v", err)
			}
		})
	}
}

func TestStartupDigestsRefuseOversizedRecords(t *testing.T) {
	intent := startupfixture.StartupIntentFixture(t)
	intent.Inputs.Artifacts.Runner = string(filepath.Separator) + strings.Repeat("x", controlrecord.MaxControlRecordSize)
	if _, err := intent.Inputs.Digest(); !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
		t.Fatalf("oversized startup inputs accepted: %v", err)
	}
	if _, err := intent.Digest(); !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
		t.Fatalf("oversized startup intent accepted: %v", err)
	}
}

func TestStartupIntentStrictDecoding(t *testing.T) {
	intent := startupfixture.StartupIntentFixture(t)
	data, err := controlrecord.MarshalCanonical(intent)
	if err != nil {
		t.Fatal(err)
	}
	var decoded infrastartup.StartupIntent
	if err = controlrecord.DecodeStrict(data, &decoded); err != nil || decoded != intent {
		t.Fatalf("canonical record did not round trip: %v", err)
	}
	for _, corrupted := range [][]byte{
		append(bytes.Clone(data), []byte("{}")...),
		bytes.Replace(data, []byte(`"protocol":3`), []byte(`"protocol":3,"protocol":3`), 1),
		bytes.Replace(data, []byte(`"protocol":3`), []byte(`"unknown":1`), 1),
	} {
		if err = controlrecord.DecodeStrict(corrupted, &decoded); err == nil {
			t.Fatal("corrupted startup JSON accepted")
		}
	}
}

func TestStartupRejectsRetiredEpochOperation(t *testing.T) {
	intent := startupfixture.StartupIntentFixture(t)
	intent.Inputs.Kind = infrastartup.StartupKind("owner-upgrade")
	if err := intent.Inputs.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("retired operation became startup: %v", err)
	}
	if _, err := intent.Inputs.Digest(); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("retired operation acquired an input digest: %v", err)
	}
}

func TestStartupRejectsRetiredEpochRecord(t *testing.T) {
	inputs := startupfixture.StartupIntentFixture(t).Inputs
	inputs.Kind = infrastartup.StartupKind("owner-upgrade")
	inputs.Artifacts, inputs.Context = infrastartup.Artifacts{}, infralaunch.LaunchContextReference{}
	data, err := controlrecord.MarshalCanonical(inputs)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.TrimSpace(data)
	data = append(data[:len(data)-1], []byte(`,"upgrade_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","upgrade_sha256":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}`)...)
	var decoded infrastartup.StartupInputs
	err = controlrecord.DecodeStrict(data, &decoded)
	if err == nil {
		err = decoded.Validate()
	}
	if err == nil {
		t.Fatal("retired owner-upgrade record became an ordinary startup")
	}
}
