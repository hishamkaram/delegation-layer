package task

import (
	"testing"
)

func TestEnumsExhaustive(t *testing.T) {
	// Liveness
	if LivenessUndetermined.String() != "undetermined" {
		t.Errorf("unexpected string: %s", LivenessUndetermined)
	}
	if LivenessRunning.String() != "running" {
		t.Errorf("unexpected string: %s", LivenessRunning)
	}
	if LivenessEnded.String() != "ended" {
		t.Errorf("unexpected string: %s", LivenessEnded)
	}
	if Liveness(99).String() != "unknown" {
		t.Errorf("unexpected string: %s", Liveness(99))
	}

	// Admission
	if AdmissionUnknown.String() != "unknown" {
		t.Errorf("unexpected string: %s", AdmissionUnknown)
	}
	if AdmissionNotAdmitted.String() != "not-admitted" {
		t.Errorf("unexpected string: %s", AdmissionNotAdmitted)
	}
	if AdmissionAdmitted.String() != "admitted" {
		t.Errorf("unexpected string: %s", AdmissionAdmitted)
	}
	if Admission(99).String() != "unknown" {
		t.Errorf("unexpected string: %s", Admission(99))
	}

	// Publication
	if PublicationUnknown.String() != "unknown" {
		t.Errorf("unexpected string: %s", PublicationUnknown)
	}
	if PublicationPending.String() != "pending" {
		t.Errorf("unexpected string: %s", PublicationPending)
	}
	if PublicationCommitted.String() != "committed" {
		t.Errorf("unexpected string: %s", PublicationCommitted)
	}
	if PublicationRejected.String() != "rejected" {
		t.Errorf("unexpected string: %s", PublicationRejected)
	}
	if Publication(99).String() != "unknown" {
		t.Errorf("unexpected string: %s", Publication(99))
	}
}
