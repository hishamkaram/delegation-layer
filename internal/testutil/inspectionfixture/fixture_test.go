package inspectionfixture

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

type fixtureFiles struct {
	dir          string
	outerPath    string
	helperPath   string
	helperConfig string
	artifactDir  string
	sentinelPath string
	sentinel     []byte
	outer        Config
	helper       HelperConfig
}

func newFixtureFiles(t *testing.T) fixtureFiles {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	helperPath := filepath.Join(dir, "inspection-helper")
	writeFixtureFile(t, helperPath, []byte("#!/bin/sh\nexit 0\n"), 0o700)
	artifactDir := filepath.Join(dir, "markers")
	if err = os.Mkdir(artifactDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sentinel := []byte("private-inspection-sentinel")
	sentinelPath := filepath.Join(dir, "sentinel")
	writeFixtureFile(t, sentinelPath, sentinel, 0o600)
	helperConfig := HelperConfig{SchemaVersion: SchemaVersion, ArtifactDir: artifactDir, SentinelPath: sentinelPath, Eligible: true}
	helperConfigPath := filepath.Join(dir, "helper.json")
	helperRaw := writeFixtureJSON(t, helperConfigPath, helperConfig)
	outer := Config{SchemaVersion: SchemaVersion, HelperExecutable: helperPath, HelperConfig: helperConfigPath, HelperConfigSHA256: taskdigest.ComputeSHA256(helperRaw), Environment: []string{"LANG=C", "FIXTURE=yes"}}
	outerPath := filepath.Join(dir, ConfigName)
	writeFixtureJSON(t, outerPath, outer)
	return fixtureFiles{dir: dir, outerPath: outerPath, helperPath: helperPath, helperConfig: helperConfigPath, artifactDir: artifactDir, sentinelPath: sentinelPath, sentinel: sentinel, outer: outer, helper: helperConfig}
}

func writeFixtureFile(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
}

func writeFixtureJSON(t *testing.T, path string, value any) []byte {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(value)
	if err != nil {
		t.Fatal(err)
	}
	writeFixtureFile(t, path, data, 0o600)
	return data
}

func fixtureRequest(dir string) taskspec.TaskRecord {
	return taskspec.TaskRecord{
		SchemaVersion:   task.SchemaVersion,
		RootID:          strings.Repeat("a", 32),
		TaskID:          strings.Repeat("b", 32),
		Provider:        "fixture:test",
		Mode:            "read-only",
		CanonicalCwd:    dir,
		RequestedConfig: taskrequest.TaskConfig{Permission: "read-only", Budget: "30s"},
		BudgetNanos:     int64(30 * time.Second),
		BriefSHA256:     taskdigest.ComputeSHA256([]byte("brief")),
		BriefLength:     int64(len("brief")),
	}
}

func fixtureProfile(request taskspec.TaskRecord) providerprofile.PreparedProfile {
	return providerprofile.PreparedProfile{
		Plan:            execution.Plan{Executable: "/usr/bin/true", Directory: request.CanonicalCwd, Predicate: predicateref.FixturePredicateRef()},
		ObservedVersion: "fixture-v2",
		Effective:       effectivepolicy.EffectiveConfig{Containment: "finite-fixture-process", Approval: "fixture-no-tools", Digest: taskdigest.ComputeSHA256([]byte("base"))},
	}
}

func TestLoadConfigStrictlyBindsHelperAndEnvironment(t *testing.T) {
	fixture := newFixtureFiles(t)
	loaded, err := loadConfig(fixture.outerPath)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.SHA256 != taskdigest.ComputeSHA256(loaded.Raw) || loaded.Config.HelperConfig != fixture.helperConfig {
		t.Fatalf("loaded=%+v", loaded)
	}
	if _, err = LoadConfig(fixture.outerPath); err != nil {
		t.Fatal(err)
	}

	raw := writeFixtureJSON(t, fixture.outerPath, struct {
		SchemaVersion      int      `json:"schema_version"`
		HelperExecutable   string   `json:"helper_executable"`
		HelperConfig       string   `json:"helper_config"`
		HelperConfigSHA256 string   `json:"helper_config_sha256"`
		Environment        []string `json:"Environment"`
	}{fixture.outer.SchemaVersion, fixture.outer.HelperExecutable, fixture.outer.HelperConfig, fixture.outer.HelperConfigSHA256, fixture.outer.Environment})
	if _, err = loadConfig(fixture.outerPath); err == nil {
		t.Fatalf("wrong-case environment accepted: %s", raw)
	}

	fixture.outer.Environment = []string{"DUP=one", "DUP=two"}
	writeFixtureJSON(t, fixture.outerPath, fixture.outer)
	if _, err = loadConfig(fixture.outerPath); err == nil {
		t.Fatal("duplicate environment accepted")
	}

	fixture.outer.Environment = nil
	writeFixtureJSON(t, fixture.outerPath, fixture.outer)
	if _, err = loadConfig(fixture.outerPath); err == nil {
		t.Fatal("implicit environment accepted")
	}
}

func TestConfigAndHelperRejectPathDigestAndDelayFaults(t *testing.T) {
	fixture := newFixtureFiles(t)
	if _, err := loadConfig(fixture.outerPath); err != nil {
		t.Fatalf("valid fixture refused: %v", err)
	}
	cases := []struct {
		name string
		edit func(*Config, *HelperConfig)
	}{
		{name: "missing helper", edit: func(cfg *Config, _ *HelperConfig) { cfg.HelperExecutable += "-missing" }},
		{name: "helper config digest", edit: func(cfg *Config, _ *HelperConfig) { cfg.HelperConfigSHA256 = strings.Repeat("0", 64) }},
		{name: "helper config delay", edit: func(_ *Config, helper *HelperConfig) { helper.DelayMS = MaxDelay.Milliseconds() + 1 }},
		{name: "helper ineligible", edit: func(_ *Config, helper *HelperConfig) { helper.Eligible = false }},
		{name: "unclean artifact", edit: func(_ *Config, helper *HelperConfig) { helper.ArtifactDir += string(filepath.Separator) + "." }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			current := fixture.outer
			helper := fixture.helper
			test.edit(&current, &helper)
			helperRaw := writeFixtureJSON(t, fixture.helperConfig, helper)
			if test.name != "helper config digest" {
				current.HelperConfigSHA256 = taskdigest.ComputeSHA256(helperRaw)
			}
			writeFixtureJSON(t, fixture.outerPath, current)
			if _, err := loadConfig(fixture.outerPath); !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("invalid fixture error=%v, want ErrInvalidConfig", err)
			}
		})
	}

	oversized := bytes.Repeat([]byte("x"), controlrecord.MaxControlRecordSize+1)
	writeFixtureFile(t, fixture.outerPath, oversized, 0o600)
	if _, err := loadConfig(fixture.outerPath); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("oversized config error=%v", err)
	}
}

func TestRunHelperWritesBoundedNaturalMarkersAndPrivateStreams(t *testing.T) {
	fixture := newFixtureFiles(t)
	var stdout, stderr bytes.Buffer
	if err := RunHelper([]string{fixture.helperConfig}, strings.NewReader("ignored"), &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	var output helperOutput
	if err := controlrecord.DecodeStrict(stdout.Bytes(), &output); err != nil {
		t.Fatal(err)
	}
	if output.SchemaVersion != SchemaVersion || !output.Eligible || output.Sentinel != string(fixture.sentinel) {
		t.Fatalf("output=%+v", output)
	}
	if !bytes.Equal(stderr.Bytes(), fixture.sentinel) {
		t.Fatalf("stderr did not carry sentinel: %q", stderr.Bytes())
	}
	invocations, err := os.ReadDir(filepath.Join(fixture.artifactDir, "invocations"))
	if err != nil || len(invocations) != 1 {
		t.Fatalf("invocations err=%v entries=%d", err, len(invocations))
	}
	invocation := filepath.Join(fixture.artifactDir, "invocations", invocations[0].Name())
	for _, marker := range []string{"started.json", "completed.json"} {
		if _, err = os.Stat(filepath.Join(invocation, marker)); err != nil {
			t.Fatalf("missing %s: %v", marker, err)
		}
	}
	if _, err = projectHelper(stdout.Bytes(), taskdigest.ComputeSHA256(fixture.sentinel), true); err != nil {
		t.Fatal(err)
	}
}

func TestRunHelperShortWriterRefusesWithoutCompletionMarker(t *testing.T) {
	fixture := newFixtureFiles(t)
	short := shortWriter{}
	var stderr bytes.Buffer
	if err := RunHelper([]string{fixture.helperConfig}, nil, short, &stderr); !errors.Is(err, ErrHelperOutput) {
		t.Fatalf("short stdout error=%v", err)
	}
	invocations, err := os.ReadDir(filepath.Join(fixture.artifactDir, "invocations"))
	if err != nil || len(invocations) != 1 {
		t.Fatalf("invocations err=%v entries=%d", err, len(invocations))
	}
	if _, err = os.Stat(filepath.Join(fixture.artifactDir, "invocations", invocations[0].Name(), "completed.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("completion marker exists after output fault: %v", err)
	}
}

type shortWriter struct{}

func (shortWriter) Write(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	return len(data) - 1, nil
}

func TestPrepareInspectionCandidateFinalizesOnlyProjectedFacts(t *testing.T) {
	fixture := newFixtureFiles(t)
	request := fixtureRequest(fixture.dir)
	candidate, err := prepareInspectionCandidate(request, fixtureProfile(request), fixture.outerPath)
	if err != nil {
		t.Fatal(err)
	}
	if candidate.Inspection == nil || candidate.Inspection.Executable != fixture.helperPath || !reflect.DeepEqual(candidate.Inspection.Arguments, []string{fixture.helperConfig}) {
		t.Fatalf("candidate inspection=%+v", candidate.Inspection)
	}
	native, err := controlrecord.MarshalCanonical(helperOutput{SchemaVersion: SchemaVersion, Sentinel: string(fixture.sentinel), Eligible: true})
	if err != nil {
		t.Fatal(err)
	}
	facts, err := candidate.Inspection.Project(native)
	if err != nil {
		t.Fatal(err)
	}
	if string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("facts=%q", facts)
	}
	prepared, err := candidate.Finalize(facts, time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Effective.Digest == fixtureProfile(request).Effective.Digest {
		t.Fatal("inspection facts did not bind effective digest")
	}
	prepared.Plan.Arguments = []string{"mutated"}
	again, err := candidate.Finalize(facts, time.Unix(2, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again.Plan.Arguments, fixtureProfile(request).Plan.Arguments) || again.Effective.Digest != prepared.Effective.Digest {
		t.Fatal("finalization retained caller mutation or observation time")
	}
	for _, invalid := range []json.RawMessage{nil, json.RawMessage(`{"eligible":false}`), json.RawMessage(`{"Eligible":true}`), json.RawMessage(`{"eligible":true,"extra":1}`)} {
		if _, err = candidate.Finalize(invalid, time.Now()); !errors.Is(err, providercontract.ErrProfileUnavailable) {
			t.Fatalf("invalid facts=%q err=%v", invalid, err)
		}
	}
}

func TestPrepareInspectionCandidateKeepsSelectedHelperAfterInstalledUpdate(t *testing.T) {
	fixture := newFixtureFiles(t)
	request := fixtureRequest(fixture.dir)
	before, err := prepareInspectionCandidate(request, fixtureProfile(request), fixture.outerPath)
	if err != nil {
		t.Fatal(err)
	}
	_, beforeDigest, err := before.Inspection.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	writeFixtureFile(t, fixture.helperPath, []byte("#!/bin/sh\n# installed helper update\nexit 0\n"), 0o700)
	after, err := prepareInspectionCandidate(request, fixtureProfile(request), fixture.outerPath)
	if err != nil {
		t.Fatalf("installed helper update refused: %v", err)
	}
	_, afterDigest, err := after.Inspection.Snapshot()
	if err != nil || beforeDigest != afterDigest || after.Inspection.ExecutableSHA256 != "" {
		t.Fatalf("helper bytes changed definition identity: before=%s after=%s err=%v", beforeDigest, afterDigest, err)
	}
	if err := os.Chmod(fixture.helperPath, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareInspectionCandidate(request, fixtureProfile(request), fixture.outerPath); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("non-executable helper accepted: %v", err)
	}
}

func TestDependenciesDisableUnownedRecorderCallbacks(t *testing.T) {
	deps := NewDependenciesForExecutable("")
	if deps.SupervisorOptions.Observer != nil || deps.ExecutionHooks.Event != nil || deps.ExecutionHooks.Start != nil || deps.ExecutionHooks.Wait != nil || deps.ExecutionHooks.Capture != nil {
		t.Fatal("inspection fixture retained supervisor recorder callbacks")
	}
}

func TestWriteAllRejectsBrokenWriters(t *testing.T) {
	if err := writeAll(errorWriter{}, []byte("x")); !errors.Is(err, ErrHelperOutput) {
		t.Fatalf("writer error=%v", err)
	}
	if err := writeAll(nil, nil); err == nil {
		t.Fatal("nil writer accepted")
	}
	if err := writeAll(io.Discard, nil); err != nil {
		t.Fatal(err)
	}
}

type errorWriter struct{}

func (errorWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
