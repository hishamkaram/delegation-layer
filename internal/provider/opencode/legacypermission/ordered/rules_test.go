package ordered

import (
	"encoding/json"
	"testing"
)

func TestOpenCodePolicyDigestRedactsSecretsButTracksPolicy(t *testing.T) {
	first, err := Digest([]byte(`{"model":"provider/one","apiKey":"secret-one"}`))
	if err != nil {
		t.Fatal(err)
	}
	second, err := Digest([]byte(`{"model":"provider/one","apiKey":"secret-two"}`))
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("credential-only configuration drift changed digest: %q != %q", first, second)
	}
	third, err := Digest([]byte(`{"model":"provider/two","apiKey":"secret-one"}`))
	if err != nil {
		t.Fatal(err)
	}
	if first == third {
		t.Fatal("effective model configuration drift did not change digest")
	}
}

func TestOpenCodePermissionRulesPreserveEvaluationOrder(t *testing.T) {
	want := map[string]json.RawMessage{"edit": json.RawMessage(`{"*":"deny","**":"allow"}`)}
	got := map[string]json.RawMessage{"edit": json.RawMessage(`{"**":"allow","*":"deny"}`)}
	if Equal(got, want) {
		t.Fatal("reordered overlapping permission rules were accepted")
	}

	first, err := Digest([]byte(`{"permission":{"edit":{"*":"deny","**":"allow"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	second, err := Digest([]byte(`{"permission":{"edit":{"**":"allow","*":"deny"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("reordered overlapping permission rules did not change the policy digest")
	}
}
