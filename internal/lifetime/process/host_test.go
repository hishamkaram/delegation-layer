package process

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func TestProcessIdentityValidationRefusesUnknownAndForeignFormats(t *testing.T) {
	for _, test := range []struct {
		host, token string
		valid       bool
	}{
		{"linux", "linux:0", true},
		{"linux", "linux:18446744073709551615", true},
		{"linux", "linux:01", false},
		{"linux", "linux:-1", false},
		{"linux", "linux:18446744073709551616", false},
		{"linux", "opaque", false},
		{"linux", "darwin:1:2", false},
		{"darwin", "darwin:1:2", true},
		{"darwin", "darwin-v2:1:2:3", true},
		{"darwin", "darwin-v2:1:bad:3", false},
		{"darwin", "linux:1", false},
		{"unknown", "linux:1", false},
	} {
		err := incarnation.ValidateHost(test.token, test.host)
		if (err == nil) != test.valid {
			t.Errorf("%s %q: %v", test.host, test.token, err)
		}
	}
	ref, err := NewProcessRef(1<<30, "unknown")
	if err != nil {
		t.Fatal(err)
	}
	if err = ValidateProcessIdentityForHost(ref); !errors.Is(err, scopeerr.ErrInvalidLaunchRef) {
		t.Fatalf("unknown absent identity: %v", err)
	}
}
