package macsession

import "testing"

func TestStatusClassifiesGraphicAccessOnlyFromSuccessfulObservation(t *testing.T) {
	cases := []struct {
		name string
		in   Observation
		want Status
	}{
		{"unavailable", Observation{}, StatusUnknown},
		{"unavailable ignores graphic bit", Observation{Attributes: sessionHasGraphicAccess}, StatusUnknown},
		// 0x2030 and 0x5020 are the attributes observed in a GUI and an SSH
		// session on the #214 host.
		{"gui login session", Observation{Available: true, SessionID: 100002, Attributes: 0x2030}, StatusGUI},
		{"ssh session", Observation{Available: true, SessionID: 101257, Attributes: 0x5020}, StatusNonGUI},
		{"zero attributes observed", Observation{Available: true, SessionID: 7}, StatusNonGUI},
	}
	for _, tc := range cases {
		if got := tc.in.Status(); got != tc.want {
			t.Errorf("%s: Status() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestValidRejectsSessionDataWithoutObservation(t *testing.T) {
	if !(Observation{}).Valid() || !(Observation{Available: true, SessionID: 3, Attributes: 0x10}).Valid() {
		t.Fatal("consistent observations rejected")
	}
	if (Observation{SessionID: 3}).Valid() || (Observation{Attributes: 0x10}).Valid() {
		t.Fatal("unavailable observation with session data accepted")
	}
}

func TestCurrentMatchesPlatformSupport(t *testing.T) {
	observed := Current()
	if !observed.Valid() {
		t.Fatalf("Current returned inconsistent observation %+v", observed)
	}
	if !Supported() && observed.Available {
		t.Fatalf("unsupported platform reported an observation %+v", observed)
	}
}
