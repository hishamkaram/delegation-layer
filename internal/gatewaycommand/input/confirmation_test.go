package input

import (
	"flag"
	"strings"
	"testing"
)

func TestGatewayRootContextConfirmationArguments(t *testing.T) {
	for _, argv := range [][]string{{"--confirm", strings.Repeat("a", 64)}, {"--offline-cutover-confirmed"}, {"--confirm", "malformed", "--offline-cutover-confirmed"}} {
		a := Arguments{Action: "repair-context"}
		fs := flag.NewFlagSet("repair-context", flag.ContinueOnError)
		RegisterFlags(fs, &a)
		if err := fs.Parse(argv); err != nil {
			t.Fatal(err)
		}
		if err := a.Validate(nil); err == nil {
			t.Fatalf("incomplete confirmation accepted: %v", argv)
		}
	}
}
