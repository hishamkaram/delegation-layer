package model

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func TestInspectModelsConfigRecordsCredentialBlindPolicyDigest(t *testing.T) {
	agentDir := pifixture.CanonicalTempDir(t)
	path := filepath.Join(agentDir, "models.json")
	contents := `{"providers":{"openai":{"apiKey":"literal","headers":{"X-Test":"value"}}}}`
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}

	source, err := Inspect(agentDir)
	if err != nil {
		t.Fatal(err)
	}
	if source.Path != path || source.Kind != Kind || !source.Present {
		t.Fatalf("unexpected source metadata: %+v", source)
	}
	if source.SHA256 == "" || source.SHA256 == taskdigest.ComputeSHA256([]byte(contents)) {
		t.Fatalf("source digest appears to hash raw model configuration: %q", source.SHA256)
	}
	changedCredentials := `{"providers":{"openai":{"apiKey":"different-secret","headers":{"X-Test":"different-value"}}}}`
	if writeErr := os.WriteFile(path, []byte(changedCredentials), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	changed, err := Inspect(agentDir)
	if err != nil {
		t.Fatal(err)
	}
	if changed.SHA256 != source.SHA256 {
		t.Fatal("credential bytes changed the model policy projection")
	}
	changedEndpoint := `{"providers":{"openai":{"apiKey":"different-secret","baseUrl":"https://different.example.invalid"}}}`
	if writeErr := os.WriteFile(path, []byte(changedEndpoint), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	endpoint, err := Inspect(agentDir)
	if err != nil {
		t.Fatal(err)
	}
	if endpoint.SHA256 == source.SHA256 {
		t.Fatal("model endpoint change did not alter policy projection")
	}
}

func TestInspectModelsConfigAllowsAbsentFile(t *testing.T) {
	source, err := Inspect(pifixture.CanonicalTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	if source.Present || source.SHA256 != "" {
		t.Fatalf("absent source=%+v", source)
	}
}

func TestInspectModelsConfigRejectsCommandValues(t *testing.T) {
	cases := map[string]string{
		"api key": `{"providers":{"openai":{"apiKey":"!printf secret"}}}`,
		"header":  `{"providers":{"openai":{"headers":{"Authorization":"!printf secret"}}}}`,
		"nested":  `{"providers":{"openai":{"modelOverrides":{"model":{"samplingParams":{"custom":"!touch /tmp/nope"}}}}}}`,
	}
	for name, contents := range cases {
		t.Run(name, func(t *testing.T) {
			agentDir := pifixture.CanonicalTempDir(t)
			if err := os.WriteFile(filepath.Join(agentDir, "models.json"), []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Inspect(agentDir); !errors.Is(err, picontract.ErrUnsupportedProfile) {
				t.Fatalf("error=%v want unsupported profile", err)
			}
		})
	}
}
