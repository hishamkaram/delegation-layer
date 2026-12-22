package session

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestLoginInventoryRequiresCompleteUserReport(t *testing.T) {
	for _, data := range []string{"UID=1000\nSessions=1\n", "Sessions=1\nUID=1000\n"} {
		ids, err := parseIDs(data, "1000")
		if err != nil || !slices.Equal(ids, []string{"1"}) {
			t.Fatalf("lingering user manager: %v, %v", ids, err)
		}
	}
	for _, data := range []string{"", "UID=1000", "UID=999\nSessions=1", "Sessions=1\nSessions=2", "UID=1000\nSessions=1 ?"} {
		if _, err := parseIDs(data, "1000"); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("ambiguous inventory %q accepted: %v", data, err)
		}
	}
}

func TestSessionPropertySelection(t *testing.T) {
	// loginctl 257 matches each --property value literally. An unknown
	// property yields empty output even when the command succeeds.
	const observed = "Id=2\nUser=1000\nTimestampMonotonic=1795189\nType=x11\nClass=user\nState=active\n"
	args := sessionArgs("2")
	var selected strings.Builder
	for line := range strings.SplitSeq(strings.TrimSpace(observed), "\n") {
		key, _, _ := strings.Cut(line, "=")
		if slices.Contains(args, "--property="+key) {
			selected.WriteString(line + "\n")
		}
	}
	r, err := decode(selected.String(), "2", "1000")
	if err != nil || !r.matches("2:1795189") {
		t.Fatalf("session lookup %q returned %q: %v", args, selected.String(), err)
	}
}

func TestExactLoginDoesNotFollowAnotherSessionOrReusedID(t *testing.T) {
	const current = "Id=c2\nUser=1001\nClass=user\nType=wayland\nState=active\nTimestampMonotonic=7500021\n"
	r, err := decode(current, "c2", "1001")
	if err != nil {
		t.Fatal(err)
	}
	other := r
	other.id = "c3"
	if _, err = selectActive([]report{r, other}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("simultaneous active sessions accepted: %v", err)
	}
	other.state = "online"
	bound, err := selectActive([]report{r, other})
	if err != nil || !r.matches(bound) || other.matches(bound) {
		t.Fatalf("did not bind unique active login: %v", err)
	}
	r.state = "online"
	if !r.matches(bound) {
		t.Fatal("user switch ended the original login")
	}
	r.state = "closing"
	if r.matches(bound) {
		t.Fatal("logout retained service")
	}
	reuse, err := decode(strings.Replace(current, "7500021", "7500041", 1), "c2", "1001")
	if err != nil || reuse.matches(bound) {
		t.Fatalf("replacement session inherited manual service: %v", err)
	}
	for _, data := range []string{current + "User=1001\n", strings.Replace(current, "1001", "1002", 1), strings.Replace(current, "7500021", "0", 1)} {
		if _, err = decode(data, "c2", "1001"); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("ambiguous login accepted: %v", err)
		}
	}
}
