package environment

import (
	"testing"
)

func TestFixtureEnvironmentIsExplicitAndUnambiguous(t *testing.T) {
	for _, env := range [][]string{nil, {"NAME"}, {"=value"}, {"A=x\x00"}, {"A=x", "A=y"}} {
		if err := Validate(env); err == nil {
			t.Fatalf("accepted invalid environment %q", env)
		}
	}
	for _, env := range [][]string{{}, {"A=", "B=literal=value"}} {
		if err := Validate(env); err != nil {
			t.Fatalf("refused explicit environment %q: %v", env, err)
		}
	}
}
