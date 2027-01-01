package refusal_test

import (
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/cli"
	"github.com/hishamkaram/delegation-layer/internal/provider/refusal"
)

func TestOneMissingCLIIsNamedAndTwoAreNot(t *testing.T) {
	absent := func(name string) error {
		_, err := cli.LocateCLI(name, []string{"PATH=" + t.TempDir()})
		if err == nil {
			t.Fatalf("%s was found in an empty directory", name)
		}
		return err
	}
	first, second := absent("first-cli"), absent("second-cli")
	for name, test := range map[string]struct {
		err  error
		want string
	}{
		"one":              {fmt.Errorf("preparing: %w", first), "first-cli"},
		"the same twice":   {errors.Join(first, absent("first-cli")), "first-cli"},
		"two":              {errors.Join(first, second), ""},
		"two, other order": {errors.Join(second, first), ""},
		"beside a fault":   {errors.Join(first, os.ErrClosed), ""},
	} {
		if got, found := refusal.MissingExecutable(test.err); got != test.want || found != (test.want != "") {
			t.Errorf("%s: %q, %t", name, got, found)
		}
	}
}
