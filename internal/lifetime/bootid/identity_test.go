package bootid

import "testing"

func TestCompareBootIDsRequiresStableComparableIdentity(t *testing.T) {
	const first = "3b76334b-df06-4d79-9863-830c44343589"
	const second = "4b76334b-df06-4d79-9863-830c44343589"
	cases := []struct {
		name, recorded, current string
		want                    Relation
	}{
		{"linux same", "linux:" + first, "linux:" + first, Same},
		{"linux different", "linux:" + first, "linux:" + second, Different},
		{"Darwin same", "darwin:boot-session:" + first, "darwin:boot-session:" + first, Same},
		{"Darwin different", "darwin:boot-session:" + first, "darwin:boot-session:" + second, Different},
		{"UUID case", "darwin:boot-session:3B76334B-DF06-4D79-9863-830C44343589", "darwin:boot-session:" + first, Same},
		{"legacy clock adjustment", "darwin:1790770768:55074", "darwin:1790771768:55074", Unknown},
		{"legacy to stable", "darwin:1790770768:55074", "darwin:boot-session:" + first, Unknown},
		{"cross OS", "linux:" + first, "darwin:boot-session:" + second, Unknown},
		{"missing", "", "linux:" + first, Unknown},
		{"unknown equal", "old-boot", "old-boot", Unknown},
		{"unknown different", "old-boot", "new-boot", Unknown},
		{"malformed Linux UUID", "linux:3b76334b-df06-4d79-9863-830c4434358z", "linux:" + first, Unknown},
		{"malformed Darwin UUID", "darwin:boot-session:" + first + "\n", "darwin:boot-session:" + second, Unknown},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := Compare(test.recorded, test.current); got != test.want {
				t.Fatalf("Compare(%q, %q) = %v, want %v", test.recorded, test.current, got, test.want)
			}
			if got := Compare(test.current, test.recorded); got != test.want {
				t.Fatalf("reverse comparison = %v, want %v", got, test.want)
			}
		})
	}
}

func TestCanonicalBootUUIDRejectsMalformedKernelValues(t *testing.T) {
	for _, value := range []string{"", "not-a-uuid", "3b76334b_df06-4d79-9863-830c44343589", "3b76334b-df06-4d79-9863-830c44343589\x00", "3b76334b-df06-4d79-9863-830c44343589 ", "3b76334b-df06-4d79-9863-830c4434358z"} {
		if _, valid := canonicalBootUUID(value); valid {
			t.Fatalf("accepted malformed boot UUID %q", value)
		}
	}
}
