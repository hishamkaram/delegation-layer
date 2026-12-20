package environment

import (
	"slices"
	"testing"
)

func TestEnvironmentRoundTripPreservesExactBytes(t *testing.T) {
	for name, environment := range map[string][]string{
		"empty":     {},
		"non-utf-8": {"A=1", "LATIN=caf\xe9", "EMPTY=", "=weird", "B=x=y"},
	} {
		t.Run(name, func(t *testing.T) {
			data, err := Encode(environment)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := Decode(data)
			if err != nil || !slices.Equal(decoded, environment) || decoded == nil {
				t.Fatalf("decoded %q err %v, want %q", decoded, err, environment)
			}
		})
	}
	if _, err := Encode([]string{"A=\x00"}); err == nil {
		t.Fatal("NUL entry accepted")
	}
	if _, err := Decode([]byte("A=1")); err == nil {
		t.Fatal("truncated environment accepted")
	}
}
