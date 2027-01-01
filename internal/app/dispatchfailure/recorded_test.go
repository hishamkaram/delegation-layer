package dispatchfailure_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/continuation"
	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/exitcode"
	"github.com/hishamkaram/delegation-layer/internal/provider"
)

// A caller of continue cannot choose the provider, so nothing in the request
// can be corrected when this Delegate does not have the recorded one.
func TestAnUnknownRecordedProviderIsNoOperandToCorrect(t *testing.T) {
	_, err := continuation.ContinuationProviderMode(provider.Catalog{}, "later:exec")
	failure := dispatchfailure.Classify(err, "not_created")
	if failure.Code != "provider_unavailable" || failure.ReasonCode != continuation.RecordedProviderUnknown || failure.NextAction != "stop_and_report" || exitcode.Classify(err, 1) != 2 {
		t.Fatalf("%+v, exit %d", failure, exitcode.Classify(err, 1))
	}
	if shown := dispatchfailure.PublicError(failure, err); shown == nil || !strings.Contains(shown.Error(), "later:exec") || strings.Contains(shown.Error(), "--provider") {
		t.Fatalf("text: %v", shown)
	}
	joined := errors.Join(err, errors.New("close failed"))
	if failure = dispatchfailure.Classify(joined, "not_created"); failure.ReasonCode != "" || failure.NextAction != "stop_and_report" {
		t.Fatalf("another fault beside it: %+v", failure)
	}
}
