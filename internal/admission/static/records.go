package static

import (
	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

type StaticOptions struct {
	Catalog  commonprovider.Catalog
	Profiles admissionprofile.Profiles
}

type PreflightStage uint8

const (
	PreflightStatic PreflightStage = iota
	PreflightPlacement
	PreflightReady
)

// PreflightResult is a detached static observation. It conveys no permission
// to launch and never claims supervised runtime or live-provider acceptance.
type PreflightResult struct {
	ProviderExecutable string
	Description        *providercontract.Description
	Stage              PreflightStage
}
