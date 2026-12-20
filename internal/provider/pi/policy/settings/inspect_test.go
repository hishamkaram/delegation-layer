package settings

import (
	"os"
	"path/filepath"
	"testing"

	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func TestInspectSettingsConfigTracksDefaultsWithoutCredentialBytes(t *testing.T) {
	agentDir := pifixture.CanonicalTempDir(t)
	path := filepath.Join(agentDir, "settings.json")
	firstContents := `{"defaultProvider":"openai","defaultModel":"gpt-5","defaultThinkingLevel":"high","apiKey":"secret-one"}`
	if err := os.WriteFile(path, []byte(firstContents), 0o600); err != nil {
		t.Fatal(err)
	}
	first, err := Inspect(path, GlobalKind)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Present || first.SHA256 == "" || first.SHA256 == taskdigest.ComputeSHA256([]byte(firstContents)) {
		t.Fatalf("unexpected settings source=%+v", first)
	}
	secondContents := `{"defaultProvider":"openai","defaultModel":"gpt-5","defaultThinkingLevel":"high","apiKey":"secret-two"}`
	if writeErr := os.WriteFile(path, []byte(secondContents), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	second, err := Inspect(path, GlobalKind)
	if err != nil {
		t.Fatal(err)
	}
	if first.SHA256 != second.SHA256 {
		t.Fatal("credential bytes changed the settings projection")
	}
	changedContents := `{"defaultProvider":"openai","defaultModel":"gpt-5.1","defaultThinkingLevel":"high","apiKey":"secret-two"}`
	if writeErr := os.WriteFile(path, []byte(changedContents), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	changed, err := Inspect(path, GlobalKind)
	if err != nil {
		t.Fatal(err)
	}
	if first.SHA256 == changed.SHA256 {
		t.Fatal("default model change did not alter settings projection")
	}
}

func TestInspectSettingsConfigAcceptsUTF8BOM(t *testing.T) {
	path := filepath.Join(pifixture.CanonicalTempDir(t), "settings.json")
	contents := append([]byte{0xef, 0xbb, 0xbf}, []byte(`{"defaultModel":"gpt-5"}`)...)
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(path, GlobalKind); err != nil {
		t.Fatalf("BOM-prefixed settings were rejected: %v", err)
	}
}
