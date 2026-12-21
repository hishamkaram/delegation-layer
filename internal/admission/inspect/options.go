package inspect

// InspectionOptions is immutable launch configuration for one preflight.
type InspectionOptions struct {
	Runner             string
	DefaultRunner      string
	RunnerOwnership    string
	PreserveGeneration bool
	// ReportStageCleanup receives a submission attempt's stage cleanup
	// failure. The record itself may be durable, so the fault is reported,
	// never treated as an admission failure. It is required.
	ReportStageCleanup func(error)
}
