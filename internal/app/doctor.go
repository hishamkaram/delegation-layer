package app

import (
	"io"
	"os"

	admissionstatic "github.com/hishamkaram/delegation-layer/internal/admission/static"
	"github.com/hishamkaram/delegation-layer/internal/app/doctor"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
)

func runDoctor(a Arguments, deps Dependencies, stdout, stderr io.Writer) int {
	self, err := os.Executable()
	report, code := observeDoctor(a, deps, self, err)
	return doctor.Write(report, code, a.JSON, stdout, stderr)
}

func observeDoctor(a Arguments, deps Dependencies, self string, selfErr error) (doctor.Report, int) {
	return doctor.Observe(a.Root, a.Provider, self, selfErr, func() predicate.Registry { return deps.storeDependencies().registry() }, func(root string) (admissionstatic.PreflightResult, error) {
		return doctor.Preflight(a.Provider, a.Cwd, a.Config, root, func() admissionstatic.StaticOptions { return staticAdmissionOptions(deps) })
	})
}
