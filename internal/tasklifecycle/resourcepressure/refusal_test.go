package resourcepressure

import (
	"context"
	"errors"
	"testing"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/resourcefixture"
)

func TestResourcePressureRefusalClassifiesWholeError(t *testing.T) {
	refusal := FromAssessment(resourcefixture.Pressure(time.Now()))
	staged := admissionfailure.WithStage("check-resources", refusal)
	if pressure, ok := ResourcePressureRefusal(staged); !ok || pressure.Metric != resourceadmission.MetricHostMemory || pressure.Basis != resourceadmission.BasisCritical {
		t.Fatalf("wrapped refusal was not classified: %+v %t", pressure, ok)
	}
	closeFault := errors.New("close store")
	for name, err := range map[string]error{
		"joined close fault":    errors.Join(staged, closeFault),
		"marker only":           admissionfailure.WithStage("check-resources", ErrResourcePressure),
		"cancellation at stage": admissionfailure.WithStage("check-resources", context.Canceled),
		"no error":              nil,
	} {
		if _, ok := ResourcePressureRefusal(err); ok {
			t.Errorf("%s was classified as a pure resource refusal: %v", name, err)
		}
		if name == "joined close fault" && (!errors.Is(err, ErrResourcePressure) || !errors.Is(err, closeFault)) {
			t.Errorf("joined error lost an identity: %v", err)
		}
	}
	if FromAssessment(resourcefixture.Clear(time.Now())) != nil || FromAssessment(resourceadmission.Assessment{}) != nil {
		t.Fatal("a clear or unobserved assessment refused admission")
	}
}
