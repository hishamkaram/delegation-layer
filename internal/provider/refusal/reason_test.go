package refusal

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestNativeFactsRefusalClassifiesTheWholeError(t *testing.T) {
	invalid, changed := NativeFactsRefusalError{Reason: NativeFactsInvalid}, NativeFactsRefusalError{Reason: NativeCapabilityChanged}
	tests := []struct {
		name   string
		err    error
		reason NativeFactsRefusalReason
		ok     bool
	}{
		{name: "invalid", err: invalid, reason: NativeFactsInvalid, ok: true},
		{name: "changed", err: changed, reason: NativeCapabilityChanged, ok: true},
		{name: "wrapped", err: fmt.Errorf("context: %w", changed), reason: NativeCapabilityChanged, ok: true},
		{name: "joined same reason", err: errors.Join(changed, changed), reason: NativeCapabilityChanged, ok: true},
		{name: "nil", err: nil},
		{name: "unknown reason", err: NativeFactsRefusalError{Reason: 9}},
		{name: "zero reason", err: NativeFactsRefusalError{}},
		{name: "plain error", err: errors.New("native detail")},
		{name: "provider sentinel", err: providercontract.ErrProfileUnavailable},
		{name: "sentinel wrapping a refusal", err: fmt.Errorf("%w: %w", providercontract.ErrProfileUnavailable, changed)},
		{name: "joined with another cause", err: errors.Join(changed, task.ErrEvidenceFault)},
		{name: "mixed reasons", err: errors.Join(changed, invalid)},
	}
	for _, test := range tests {
		reason, ok := NativeFactsRefusal(test.err)
		if ok != test.ok || (ok && reason != test.reason) {
			t.Errorf("%s: reason=%d ok=%v, want %d/%v", test.name, reason, ok, test.reason, test.ok)
		}
	}
}

func TestNativeCapabilityUnavailableRequiresTheWholeUnavailableRefusal(t *testing.T) {
	changed := NativeFactsRefusalError{Reason: NativeCapabilityChanged}
	tests := map[string]struct {
		err  error
		want bool
	}{
		"selector refusal":          {err: fmt.Errorf("%w: %w", providercontract.ErrProfileUnavailable, changed), want: true},
		"catalog-wrapped refusal":   {err: fmt.Errorf("%w: %w", providercontract.ErrProfileUnavailable, fmt.Errorf("%w: %w", providercontract.ErrProfileUnavailable, changed)), want: true},
		"unavailable only":          {err: providercontract.ErrProfileUnavailable},
		"refusal only":              {err: changed},
		"invalid projection":        {err: fmt.Errorf("%w: %w", providercontract.ErrProfileUnavailable, NativeFactsRefusalError{Reason: NativeFactsInvalid})},
		"joined with another fault": {err: errors.Join(fmt.Errorf("%w: %w", providercontract.ErrProfileUnavailable, changed), task.ErrEvidenceFault)},
	}
	for name, test := range tests {
		if got := NativeCapabilityUnavailable(test.err); got != test.want {
			t.Errorf("%s: NativeCapabilityUnavailable=%v, want %v", name, got, test.want)
		}
	}
}

func TestNativeFactsRefusalTextIsFixed(t *testing.T) {
	for _, refusal := range []NativeFactsRefusalError{{Reason: NativeFactsInvalid}, {Reason: NativeCapabilityChanged}, {Reason: 9}} {
		if message := refusal.Error(); message == "" || strings.ContainsAny(message, "{}\"") {
			t.Errorf("refusal %d message=%q", refusal.Reason, message)
		}
	}
}
