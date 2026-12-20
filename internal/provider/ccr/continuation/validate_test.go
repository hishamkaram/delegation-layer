package continuation

import (
	"errors"
	"testing"

	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr/internal/requestfixture"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestContinuationModelChangeFollowsRecordedRoute(t *testing.T) {
	predecessor := requestfixture.Request()
	successor := predecessor
	successor.RequestedConfig.Model = "other-alias"
	for name, test := range map[string]struct {
		reference predicateref.PredicateRef
		wantErr   error
	}{
		"route-preserving": {reference: ccrcontract.Reference(predecessor.Mode), wantErr: providerpermission.ErrUnsupportedOption},
		"modeled":          {reference: ccrcontract.ModeledReference(predecessor.Mode)},
		"previous":         {reference: ccrcontract.PreviousReference(predecessor.Mode)},
		"historical":       {reference: ccrcontract.HistoricalReference(predecessor.Mode)},
	} {
		t.Run(name, func(t *testing.T) {
			err := Validate(predecessor, taskmeta.MetaRecord{Predicate: test.reference}, successor)
			if test.wantErr == nil && err != nil {
				t.Fatalf("changed model continuation error = %v, want nil", err)
			}
			if test.wantErr != nil && !errors.Is(err, test.wantErr) {
				t.Fatalf("changed model continuation error = %v, want %v", err, test.wantErr)
			}
		})
	}
	if err := Validate(predecessor, taskmeta.MetaRecord{Predicate: ccrcontract.Reference(predecessor.Mode)}, predecessor); err != nil {
		t.Fatalf("unchanged model continuation error = %v", err)
	}
}
