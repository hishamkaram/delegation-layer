package metarecord

import (
	"bytes"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/internal/policyfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/internal/sealfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/startedrecord"
)

func TestMetaProviderVersionIsOptionalObservation(t *testing.T) {
	record := fixtureMeta(t)
	record.ProviderVersion = ""
	if err := ValidateMetaRecord(&record); err != nil {
		t.Fatalf("observed meta without provider version rejected: %v", err)
	}
	for _, version := range []string{" ", "\t"} {
		record.ProviderVersion = version
		if err := ValidateMetaRecord(&record); err == nil {
			t.Fatalf("blank present provider version %q was accepted", version)
		}
	}
	pending := fixtureMeta(t)
	pending.ProviderVersion = ""
	pending.RuntimePreflightSHA256 = taskdigest.ComputeSHA256([]byte("capability"))
	pending.EnvironmentRecorded = true
	if err := ValidateMetaRecord(&pending); err != nil {
		t.Fatalf("pending meta rejected: %v", err)
	}
	pending.ProviderVersion = "provider-v1"
	if err := ValidateMetaRecord(&pending); err == nil {
		t.Fatal("pending meta with an observed provider version was accepted")
	}
}

// TestProviderObservationRecordsRoundTripCanonically pins the persisted forms:
// meta always encodes provider_version (empty when unobserved), while start and
// seal records omit absent provider observation fields.
func TestProviderObservationRecordsRoundTripCanonically(t *testing.T) {
	pending := fixtureMeta(t)
	pending.ProviderVersion = ""
	pending.RuntimePreflightSHA256 = taskdigest.ComputeSHA256([]byte("capability"))
	pending.EnvironmentRecorded = true
	observed := fixtureMeta(t)
	observed.ProviderVersion = ""
	for name, record := range map[string]MetaRecord{"pending": pending, "observed-without-version": observed} {
		data := assertCanonicalRoundTrip(t, record, func(r *MetaRecord) error { return ValidateMetaRecord(r) })
		if !bytes.Contains(data, []byte(`"provider_version":""`)) {
			t.Fatalf("%s meta omitted explicit empty provider_version: %s", name, data)
		}
	}

	started := startedrecord.ProviderStartedRecord{
		SchemaVersion: task.SchemaVersion, RootID: strings.Repeat("1", 32), TaskID: strings.Repeat("2", 32),
		SpecSHA256: taskdigest.ComputeSHA256([]byte("spec")), MetaSHA256: taskdigest.ComputeSHA256([]byte("meta")),
		StartedAt: "2026-09-13T00:00:00Z", ProviderExecutable: "/provider",
	}
	data := assertCanonicalRoundTrip(t, started, func(r *startedrecord.ProviderStartedRecord) error {
		return startedrecord.ValidateProviderStartedRecord(r)
	})
	if bytes.Contains(data, []byte("provider_version")) || bytes.Contains(data, []byte("provider_sha256")) {
		t.Fatalf("path-only start record encoded absent observations: %s", data)
	}
	populated := started
	populated.ProviderVersion = "provider-v1"
	populated.ProviderSHA256 = taskdigest.ComputeSHA256([]byte("provider"))
	assertCanonicalRoundTrip(t, populated, func(r *startedrecord.ProviderStartedRecord) error {
		return startedrecord.ValidateProviderStartedRecord(r)
	})
	historical := started
	historical.ProviderExecutable = ""
	assertCanonicalRoundTrip(t, historical, func(r *startedrecord.ProviderStartedRecord) error {
		return startedrecord.ValidateProviderStartedRecord(r)
	})

	seal := *sealfixture.New(t, []byte("stdout"))
	seal.ProviderExecutable = "/provider"
	data = assertCanonicalRoundTrip(t, seal, func(r *exitrecord.ProviderExitRecord) error { return exitrecord.ValidateProviderExitRecord(r) })
	if bytes.Contains(data, []byte("provider_version")) || bytes.Contains(data, []byte("provider_sha256")) {
		t.Fatalf("path-only seal encoded absent observations: %s", data)
	}
	seal.ProviderSHA256 = "invalid"
	if err := exitrecord.ValidateProviderExitRecord(&seal); err == nil {
		t.Fatal("seal with malformed present provider digest was accepted")
	}
}

func assertCanonicalRoundTrip[T any](t *testing.T, record T, validate func(*T) error) []byte {
	t.Helper()
	if err := validate(&record); err != nil {
		t.Fatalf("record rejected: %v", err)
	}
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	var decoded T
	if err = controlrecord.DecodeStrict(data, &decoded); err != nil {
		t.Fatalf("canonical record did not decode: %v", err)
	}
	if err = validate(&decoded); err != nil {
		t.Fatalf("decoded record rejected: %v", err)
	}
	again, err := controlrecord.MarshalCanonical(decoded)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, again) {
		t.Fatalf("canonical bytes changed after round trip:\n%s\n%s", data, again)
	}
	return data
}

func TestValidateMetaRecordCallsEffectivePolicyValidation(t *testing.T) {
	valid := fixtureMeta(t)
	valid.EffectiveConfig.Policy = policyfixture.Details()
	if err := ValidateMetaRecord(&valid); err != nil {
		t.Fatal(err)
	}
	valid.EffectiveConfig.Policy.ProfileRevision = ""
	if err := ValidateMetaRecord(&valid); err == nil {
		t.Fatal("invalid effective policy accepted by meta validation")
	}
}
