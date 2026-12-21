package advisory

import (
	"strings"
	"testing"
)

func TestWarningsAreBoundedPolicyAdvisories(t *testing.T) {
	for _, zone := range []string{"UTC", "Etc/UTC", "GMT", "Etc/GMT+5"} {
		warnings := Warnings("0 0 29 2 *", zone)
		if len(warnings) != 1 || warnings[0].Code != "calendar_omission" || !strings.Contains(warnings[0].Message, "leap years") {
			t.Fatalf("fixed zone %q warnings: %+v", zone, warnings)
		}
	}
	warnings := Warnings("30 2 * * *", "America/New_York")
	if len(warnings) != 2 || warnings[1].Code != "timezone_omission" {
		t.Fatalf("zone policy advisory missing: %+v", warnings)
	}
	warnings[0].Message = "caller mutation"
	if fresh := Warnings("30 2 * * *", "America/New_York"); fresh[0].Message == "caller mutation" {
		t.Fatal("warnings share mutable output")
	}
	if Warnings("@daily", "UTC") != nil || Warnings("* * * * *", "Local") != nil {
		t.Fatal("invalid definition advertised warnings")
	}
}
