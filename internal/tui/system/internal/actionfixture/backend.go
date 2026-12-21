package actionfixture

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app"
	doctorreport "github.com/hishamkaram/delegation-layer/internal/app/doctor"
	"github.com/hishamkaram/delegation-layer/internal/app/providerview"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

// Any unexpected call into the embedded nil Workbench fails this test: loading
// System is allowed only compiled provider discovery, never native probes.
type Backend struct {
	*app.Workbench
	DoctorReport doctorreport.Report
	StaticCalls  int
	Devices      []app.Arguments
	Preflights   []app.Arguments
}

func (p *Backend) Providers() providerview.Response {
	p.StaticCalls++
	return providerview.Response{Providers: []providercontract.Description{{ID: "claude:print", SupportedModes: []string{"read-only"}}}}
}

func (p *Backend) Device(_ context.Context, a app.Arguments) app.OperationResult {
	p.Devices = append(p.Devices, a)
	return app.OperationResult{}
}

func (p *Backend) Preflight(_ context.Context, a app.Arguments) app.OperationResult {
	p.Preflights = append(p.Preflights, a)
	return app.OperationResult{}
}

func (p *Backend) Doctor(_ app.Arguments) (doctorreport.Report, int) { return p.DoctorReport, 0 }
