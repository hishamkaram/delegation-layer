package interactionmode_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestSettleUsesTheFallbackOnlyForAnOmittedChoice(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		interactive, omitted, fallback bool
		want                           interactionmode.Mode
	}{
		{"interactive over ordinary default", true, false, false, interactionmode.Interactive},
		{"interactive over interactive default", true, false, true, interactionmode.Interactive},
		{"ordinary over ordinary default", false, false, false, interactionmode.Ordinary},
		{"ordinary over interactive default", false, false, true, interactionmode.Ordinary},
		{"omitted with ordinary default", false, true, false, interactionmode.Ordinary},
		{"omitted with interactive default", false, true, true, interactionmode.Interactive},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := interactionmode.Of(interactionmode.Settle(tc.interactive, tc.omitted, tc.fallback)); got != tc.want {
				t.Fatalf("mode = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNewTaskTakesOnlyItsOwnProvidersDefault(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		task                     interactionmode.NewTask
		interactive, fromDefault bool
		unsettled                bool
	}{
		{name: "provider default", task: interactionmode.NewTask{Omitted: true, ProviderDefault: true}, interactive: true, fromDefault: true},
		{name: "ordinary provider", task: interactionmode.NewTask{Omitted: true}},
		{name: "explicit interactive is not the default's doing", task: interactionmode.NewTask{Interactive: true, ProviderDefault: true}, interactive: true},
		{name: "explicit ordinary", task: interactionmode.NewTask{ProviderDefault: true}},
		{name: "channel without the choice", task: interactionmode.NewTask{Omitted: true, NoDefault: true, ProviderDefault: true}},
		{name: "provider not picked yet", task: interactionmode.NewTask{Omitted: true, Auto: true}, unsettled: true},
		{name: "explicit choice needs no provider", task: interactionmode.NewTask{Interactive: true, Auto: true}, interactive: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			interactive, fromDefault, settled := tc.task.Settle()
			if interactive != tc.interactive || fromDefault != tc.fromDefault || settled == tc.unsettled {
				t.Fatalf("interactive=%t fromDefault=%t settled=%t", interactive, fromDefault, settled)
			}
		})
	}
}

func TestRetryAcceptsAnOmittedOrMatchingChoice(t *testing.T) {
	for _, saved := range []bool{false, true} {
		if !interactionmode.Accepts(false, true, saved) || !interactionmode.Accepts(saved, false, saved) {
			t.Errorf("saved interactive=%t refused an omitted or matching retry", saved)
		}
		if interactionmode.Accepts(!saved, false, saved) {
			t.Errorf("saved interactive=%t accepted the opposite explicit choice", saved)
		}
	}
}

func TestCheckDefaultBlamesTheDefaultOnlyWhenOrdinaryWouldPass(t *testing.T) {
	unsupported, broken := errors.New("interaction unavailable"), errors.New("broken either way")
	request := taskspec.TaskRecord{}
	request.RequestedConfig.Interactive = true
	for _, tc := range []struct {
		name                  string
		interactive, ordinary error
		want                  error
		guided                bool
	}{
		{name: "supported"},
		{name: "only interactive refused", interactive: unsupported, want: unsupported, guided: true},
		{name: "refused in both modes", interactive: broken, ordinary: broken, want: broken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := interactionmode.CheckDefault(request, func(r taskspec.TaskRecord) error {
				if r.RequestedConfig.Interactive {
					return tc.interactive
				}
				return tc.ordinary
			})
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			var refused *interactionmode.DefaultRefusedError
			if errors.As(err, &refused) != tc.guided {
				t.Fatalf("default blamed = %t, want %t: %v", !tc.guided, tc.guided, err)
			}
			if tc.guided && !strings.Contains(err.Error(), "--interactive=false") {
				t.Fatalf("refusal %q does not name the ordinary choice", err)
			}
		})
	}
}
