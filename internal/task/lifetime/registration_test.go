package lifetime

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/internal/placementfixture"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestLifetimeRegistrationValidatesPresentPlacementAfterLegacyFields(t *testing.T) {
	record := validLifetimeRegistration()
	record.CustodyPlacement = placementfixture.Valid()
	if err := ValidateLifetimeRegistrationRecord(&record); err != nil {
		t.Fatalf("registration with valid placement rejected: %v", err)
	}
	record.CustodyPlacement.PoolRoot = "relative"
	if err := ValidateLifetimeRegistrationRecord(&record); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("registration with invalid placement: %v", err)
	}

	// Legacy checks keep their precedence, so existing callers see the same
	// error for an already-invalid registration.
	record.OwnerKind = "unknown"
	if err := ValidateLifetimeRegistrationRecord(&record); !errors.Is(err, taskfault.ErrInvalidEnum) {
		t.Fatalf("legacy error did not precede placement error: %v", err)
	}
	record = validLifetimeRegistration()
	record.CreatedAt = "invalid"
	record.CustodyPlacement = &lifetimeplacement.LifetimeCustodyPlacement{}
	if err := ValidateLifetimeRegistrationRecord(&record); err == nil || errors.Is(err, taskfault.ErrUnsupportedSchema) {
		t.Fatalf("legacy timestamp error did not precede placement error: %v", err)
	}
}

func TestLifetimeRegistrationStrictJSONRefusesMalformedPlacement(t *testing.T) {
	const poolID = `"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`
	for _, tc := range []struct {
		name      string
		placement string
	}{
		{"null", `null`},
		{"not an object", `"/var/lib/pool"`},
		{"array", `[]`},
		{"empty object", `{}`},
		{"missing version", `{"pool_root":"/p","pool_id":` + poolID + `}`},
		{"missing pool root", `{"version":1,"pool_id":` + poolID + `}`},
		{"missing pool id", `{"version":1,"pool_root":"/p"}`},
		{"null version", `{"version":null,"pool_root":"/p","pool_id":` + poolID + `}`},
		{"null pool root", `{"version":1,"pool_root":null,"pool_id":` + poolID + `}`},
		{"null pool id", `{"version":1,"pool_root":"/p","pool_id":null}`},
		{"string version", `{"version":"1","pool_root":"/p","pool_id":` + poolID + `}`},
		{"fractional version", `{"version":1.5,"pool_root":"/p","pool_id":` + poolID + `}`},
		{"numeric pool root", `{"version":1,"pool_root":7,"pool_id":` + poolID + `}`},
		{"numeric pool id", `{"version":1,"pool_root":"/p","pool_id":7}`},
		{"unknown field", `{"version":1,"pool_root":"/p","pool_id":` + poolID + `,"uid":0}`},
		{"noncanonical case", `{"version":1,"Pool_Root":"/p","pool_id":` + poolID + `}`},
		{"duplicate field", `{"version":1,"pool_root":"/p","pool_root":"/q","pool_id":` + poolID + `}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(legacyLifetimeRegistrationJSON + `,"custody_placement":` + tc.placement + "}\n")
			var decoded LifetimeRegistrationRecord
			if err := controlrecord.DecodeStrict(data, &decoded); err == nil {
				t.Fatalf("malformed placement accepted: %+v", decoded.CustodyPlacement)
			}
		})
	}
	duplicate := []byte(legacyLifetimeRegistrationJSON + custodyPlacementJSON + custodyPlacementJSON + "}\n")
	var decoded LifetimeRegistrationRecord
	if err := controlrecord.DecodeStrict(duplicate, &decoded); err == nil {
		t.Fatal("duplicate custody_placement member accepted")
	}
}

func TestLifetimeRegistrationPlacementIsRefusedByValueAfterDecode(t *testing.T) {
	data := []byte(strings.Replace(legacyLifetimeRegistrationJSON+custodyPlacementJSON+"}\n", `"version":1`, `"version":2`, 1))
	var decoded LifetimeRegistrationRecord
	if err := controlrecord.DecodeStrict(data, &decoded); err != nil {
		t.Fatalf("well-shaped placement rejected by decoder: %v", err)
	}
	if err := ValidateLifetimeRegistrationRecord(&decoded); !errors.Is(err, taskfault.ErrUnsupportedSchema) {
		t.Fatalf("unsupported placement version: %v", err)
	}
}
