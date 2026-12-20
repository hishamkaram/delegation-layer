package savedprofile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Historical bytes are test input only. Product migration uses the public SDK
// owner, never this fixture encoder or direct profile/credential edits.
func Downgrade(t *testing.T, directory string) {
	t.Helper()
	path := filepath.Join(directory, "profile.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]json.RawMessage
	if err = json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	document["schema_version"] = json.RawMessage(`2`)
	// Access was introduced in schema 4; real schema 2 never contained it.
	delete(document, "access")
	document["providers"] = json.RawMessage(`[{"provider":"private-legacy-policy-canary","permissions":["read-only"],"max_budget_seconds":1}]`)
	var workspaces []map[string]json.RawMessage
	if err = json.Unmarshal(document["workspaces"], &workspaces); err != nil {
		t.Fatal(err)
	}
	for _, workspace := range workspaces {
		workspace["providers"] = document["providers"]
	}
	document["workspaces"], err = json.Marshal(workspaces)
	if err != nil {
		t.Fatal(err)
	}
	data, err = json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
