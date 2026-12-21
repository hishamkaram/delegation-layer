package collection

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
)

type CollectionOptions struct {
	Watch             time.Duration
	ObserveSupervisor bool
	Supervisor        superroute.SupervisorOptions
	Catalog           commonprovider.Catalog
	Registry          func() predicate.Registry
	// ReportMaintenanceDeferral receives an observed refusal within its polling
	// attempt, before a later attempt replaces the derived observation fields.
	ReportMaintenanceDeferral func(error)
}
