package definition

import (
	"strings"
	"testing"
)

func TestServiceDefinitionEscapesSelectedArguments(t *testing.T) {
	c := Spec{Executable: `/Applications/Delegate $%.app/native`, ProfileDirectory: `/Users/owner/profile & "quoted" $%`, Path: `/Users/owner/a%:/Users/$HOME/bin`}
	for _, platform := range []Platform{Linux, MacOS} {
		c.Platform = platform
		data, err := Render(c, "safe-name")
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if platform == Linux {
			for _, expected := range []string{`Type=exec`, `ExitType=main`, `KillMode=process`, `SendSIGKILL=no`, `Delegate=yes`, `TimeoutStopSec=infinity`, `Restart=no`, `"/Applications/Delegate $$%%.app/native"`, `Environment="PATH=/Users/owner/a%%:/Users/$HOME/bin"`} {
				if !strings.Contains(text, expected) {
					t.Fatalf("missing %q: %s", expected, text)
				}
			}
		} else {
			for _, expected := range []string{`<key>AbandonProcessGroup</key><true/>`, `<key>ExitTimeOut</key><integer>0</integer>`, `<key>KeepAlive</key><false/>`, `profile &amp; &#34;quoted&#34; $%`} {
				if !strings.Contains(text, expected) {
					t.Fatalf("missing %q: %s", expected, text)
				}
			}
		}
	}
}
