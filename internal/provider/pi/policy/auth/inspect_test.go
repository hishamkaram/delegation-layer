package auth

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
)

func TestInspectAuthConfigRecordsShapeWithoutCredentialBytes(t *testing.T) {
	agentDir := pifixture.CanonicalTempDir(t)
	path := filepath.Join(agentDir, "auth.json")
	firstContents := `{"openai":{"type":"api_key","key":"secret-one"},"anthropic":{"type":"oauth","access":"access-one","refresh":"refresh-one","expires":1}}`
	if err := os.WriteFile(path, []byte(firstContents), 0o600); err != nil {
		t.Fatal(err)
	}
	first, err := Inspect(agentDir)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Present || first.SHA256 == "" {
		t.Fatalf("unexpected auth source=%+v", first)
	}
	secondContents := `{"openai":{"type":"api_key","key":"secret-two"},"anthropic":{"type":"oauth","access":"access-two","refresh":"refresh-two","expires":2}}`
	if writeErr := os.WriteFile(path, []byte(secondContents), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	second, err := Inspect(agentDir)
	if err != nil {
		t.Fatal(err)
	}
	if first.SHA256 != second.SHA256 {
		t.Fatal("credential bytes changed the nonsecret auth projection")
	}
}

func TestInspectAuthConfigRejectsCommandValuedAPIKey(t *testing.T) {
	agentDir := pifixture.CanonicalTempDir(t)
	contents := `{"openai":{"type":"api_key","key":"!printf secret"}}`
	if err := os.WriteFile(filepath.Join(agentDir, "auth.json"), []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(agentDir); !errors.Is(err, picontract.ErrUnsupportedProfile) {
		t.Fatalf("error=%v want unsupported profile", err)
	}
}
