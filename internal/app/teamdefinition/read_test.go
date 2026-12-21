package teamdefinition

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	teamfixture "github.com/hishamkaram/delegation-layer/internal/app/teamcommand/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

func TestTeamsDefinitionInputUsesStrictBoundedTransport(t *testing.T) {
	definition, err := Read("-", strings.NewReader(teamfixture.Definition))
	if err != nil || definition.ID != "review" {
		t.Fatalf("stdin definition=%+v err=%v", definition, err)
	}
	path := filepath.Join(t.TempDir(), "definition.json")
	if err = os.WriteFile(path, []byte(teamfixture.Definition), 0o600); err != nil {
		t.Fatal(err)
	}
	definition, err = Read(path, strings.NewReader("ignored"))
	if err != nil || definition.ID != "review" {
		t.Fatalf("file definition=%+v err=%v", definition, err)
	}
	for _, data := range []string{
		"", teamfixture.Definition + `{}`, `{"schema_version":2}`, strings.Replace(teamfixture.Definition, `"purpose":`, `"unknown":`, 1),
	} {
		if _, err = Read("-", strings.NewReader(data)); !errors.Is(err, contract.ErrInvalidDefinition) {
			t.Fatalf("invalid definition accepted or lost identity: %v", err)
		}
	}
	if _, err = Read("-", strings.NewReader(strings.Repeat(" ", controlrecord.MaxControlRecordSize+1))); !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
		t.Fatalf("oversized input: %v", err)
	}
	if _, err = Read("-", nil); !errors.Is(err, contract.ErrInvalidDefinition) {
		t.Fatalf("missing injected input: %v", err)
	}
	if _, err = Read(path+"-missing", nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file IO failure: %v", err)
	}
}
