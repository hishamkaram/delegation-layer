package gateway_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
)

func TestGatewayCommandGrammarAndWorkspaceApproval(t *testing.T) {
	for _, argv := range [][]string{
		{"gateway", "connect", "https://gateway.example", "--headless", "--json"},
		{"gateway", "connect", "https://gateway.example", "--headless", "--token-file", "-"},
		{"gateway", "workspace", "allow", ".", "--alias", "approved"},
		{"gateway", "workspace", "update", strings.Repeat("a", 32), "--alias", "renamed", "--expected-revision", "1"},
		{"gateway", "workspace", "remove", strings.Repeat("a", 32), "--expected-revision", "2"},
		{"gateway", "upgrade", "--preview"},
		{"gateway", "upgrade", "--preview", "--observe-invocation", "--json"},
		{"gateway", "upgrade", "--preview", "--observe-progress", "--json"},
		{"gateway", "upgrade", "--accept-execution-policy-removal"},
		{"gateway", "upgrade", "--accept-execution-policy-removal", "--resume-retained-current", "--json"},
		{"gateway", "status"},
		{"gateway", "doctor"},
		{"gateway", "disconnect"},
		{"gateway", "disconnect", "--revoke", "--headless"},
		{"gateway", "connect", "https://gateway.example", "--foreground"},
		{"gateway", "serve"},
		{"gateway", "service", "install"},
		{"gateway", "service", "start"},
		{"gateway", "service", "stop"},
		{"gateway", "service", "status"},
		{"gateway", "service", "uninstall"},
	} {
		if _, err := commandparser.ParseArguments(argv); err != nil {
			t.Fatalf("parse %v: %v", argv, err)
		}
	}
	for _, argv := range [][]string{
		{"gateway", "connect", "http://gateway.example"},
		{"gateway", "connect", "https://gateway.example/mcp"},
		{"gateway", "connect", "https://gateway.example", "--model", "selected"},
		{"gateway", "connect", "https://gateway.example", "--provider", "claude:print", "--provider", "codex:exec"},
		{"gateway", "connect", "https://gateway.example", "--root", "relative"},
		{"gateway", "workspace", "allow"},
		{"gateway", "workspace", "update", strings.Repeat("a", 32), "--alias", "changed"},
		{"gateway", "workspace", "update", strings.Repeat("a", 32), "--expected-revision", "1"},
		{"gateway", "upgrade"},
		{"gateway", "upgrade", "--observe-invocation"},
		{"gateway", "upgrade", "--resume-retained-current"},
		{"gateway", "upgrade", "--preview", "--resume-retained-current"},
		{"gateway", "upgrade", "--accept-execution-policy-removal", "--resume-retained-current", "--observe-progress"},
		{"gateway", "upgrade", "--accept-execution-policy-removal", "--resume-retained-current", "--gui-upgrade-request", "/private/request"},
		{"gateway", "upgrade", "--observe-progress"},
		{"gateway", "upgrade", "--preview", "--observe-invocation", "--observe-progress"},
		{"gateway", "upgrade", "--observe-progress", "--resume-retained-current", "--accept-execution-policy-removal"},
		{"gateway", "upgrade", "--preview", "--observe-progress", "--gui-upgrade-request", "/private/request"},
		{"gateway", "upgrade", "--observe-invocation", "--accept-execution-policy-removal"},
		{"gateway", "upgrade", "--preview", "--observe-invocation", "--gui-upgrade-request", "/private/request"},
		{"gateway", "upgrade", "--preview", "--accept-execution-policy-removal"},
		{"gateway", "serve", "extra"},
		{"gateway", "disconnect", "--headless"},
		{"gateway", "service", "restart"},
	} {
		if _, err := commandparser.ParseArguments(argv); err == nil {
			t.Fatalf("accepted %v", argv)
		}
	}
}

func TestGatewayHelpUsesRegisteredNestedFlags(t *testing.T) {
	for _, tc := range []struct {
		path  []string
		flags []string
	}{
		{path: []string{"gateway", "connect"}, flags: []string{"--profile", "--foreground", "--headless", "--token-file"}},
		{path: []string{"gateway", "workspace", "allow"}, flags: []string{"--profile", "--alias"}},
		{path: []string{"gateway", "disconnect"}, flags: []string{"--profile", "--revoke", "--headless"}},
		{path: []string{"gateway", "service", "start"}, flags: []string{"--profile"}},
		{path: []string{"gateway", "serve"}, flags: []string{"--profile"}},
		{path: []string{"gateway", "upgrade"}, flags: []string{"--profile", "--preview", "--observe-invocation", "--observe-progress", "--accept-execution-policy-removal"}},
	} {
		text, err := commandparser.HelpText(tc.path)
		if err != nil {
			t.Fatalf("missing nested help for %v: %v", tc.path, err)
		}
		for _, flag := range tc.flags {
			if !strings.Contains(text, flag) {
				t.Fatalf("missing %s help for %v", flag, tc.path)
			}
		}
	}
}

func TestGatewayPublicCommandsRejectExecutionPolicySeeds(t *testing.T) {
	for _, command := range [][]string{{"gateway", "connect", "https://gateway.example"}, {"gateway", "workspace", "allow", "."}, {"gateway", "workspace", "update", strings.Repeat("a", 32), "--alias", "renamed", "--expected-revision", "1"}} {
		for _, option := range []struct{ name, value string }{{"provider", "claude:print"}, {"model", "explicit-model"}, {"effort", "high"}, {"permission", "read-only"}, {"max-budget", "1m"}} {
			arguments := append(append([]string(nil), command...), "--"+option.name, option.value)
			if _, err := commandparser.ParseArguments(arguments); err == nil {
				t.Fatalf("Gateway still accepts execution policy seed: %v", arguments)
			}
		}
	}
}
