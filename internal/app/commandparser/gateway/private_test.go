package gateway_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
)

func TestGatewayGUIUpgradePrivateEntryGrammar(t *testing.T) {
	locator := filepath.Join(t.TempDir(), "request.json")
	valid := []string{"gateway", "upgrade", "--accept-execution-policy-removal", "--gui-upgrade-request", locator}
	arguments, err := app.ParseArguments(valid)
	if err != nil || arguments.Gateway.GUIUpgradeRequest != locator {
		t.Fatalf("fixed private upgrade entry unavailable: %v", err)
	}
	for _, argv := range [][]string{
		{"gateway", "upgrade", "--preview", "--gui-upgrade-request", locator},
		{"gateway", "upgrade", "--accept-execution-policy-removal", "--gui-upgrade-request", "relative.json"},
		{"gateway", "serve", "--gui-upgrade-request", locator},
	} {
		if _, parseErr := app.ParseArguments(argv); parseErr == nil {
			t.Fatalf("private upgrade flag escaped its fixed accepted entry: %q", argv)
		}
	}
	help, err := commandparser.HelpText([]string{"gateway", "upgrade"})
	if err != nil || strings.Contains(help, "gui-upgrade-request") {
		t.Fatalf("private request locator entered public help: %v", err)
	}
	for _, name := range []string{"--profile", "--preview", "--accept-execution-policy-removal"} {
		if !strings.Contains(help, name) {
			t.Fatalf("legitimate public upgrade flag hidden: %s", name)
		}
	}
}
