package app

import "testing"

func TestGatewayAccessPublicCLILeavesInstallationUpgradeSeparate(t *testing.T) {
	for _, test := range []struct {
		args           []string
		action, access string
	}{
		{[]string{"gateway", "access", "show"}, "access", "show"},
		{[]string{"gateway", "access", "set", "unrestricted"}, "access", "set"},
		{[]string{"gateway", "access", "migrate", "--adopt-unrestricted", "--accept-execution-policy-removal"}, "access", "migrate"},
	} {
		parsed, err := ParseArguments(test.args)
		if err != nil || parsed.Gateway.Action != test.action || parsed.Gateway.AccessAction != test.access {
			t.Fatalf("access route lost its exact typed command: %+v %v", parsed, err)
		}
	}
	if _, err := ParseArguments([]string{"gateway", "upgrade", "--adopt-unrestricted"}); err == nil {
		t.Fatal("installation upgrade accepted profile access migration authority")
	}
}
