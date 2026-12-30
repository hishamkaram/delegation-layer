package orphanbudget

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestStepsReportEachDurationAndTheFailedStep(t *testing.T) {
	for _, test := range []struct {
		name   string
		failed bool
		want   string
	}{
		{"passed", false, "time by step: build 41s, restart 2.5s"},
		{"failed", true, "time by step: build 41s, restart 2.5s; failed during restart"},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				steps := &Steps{}
				steps.Begin("build")
				time.Sleep(41 * time.Second)
				steps.Begin("restart")
				time.Sleep(2500 * time.Millisecond)
				if got := steps.report(time.Now(), test.failed); got != test.want {
					t.Fatalf("report = %q, want %q", got, test.want)
				}
			})
		})
	}
}
