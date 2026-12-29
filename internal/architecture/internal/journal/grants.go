// Package journal defines who may persist control records. The architecture
// guard consumes these same grants for writer classification and access.
package journal

// Grant confines a control primitive to the packages that own its journal.
// A grant must be used. Moving an owner requires moving its authority with it.
type Grant struct {
	Method string
	Owners []string
}

func Grants() []Grant {
	const transaction = "(*internal/taskdir.ControlTransaction)."
	const directory = "(*internal/taskdir.ControlDir)."
	return []Grant{
		{transaction + "Put", []string{
			"internal/taskdir",
			"internal/inspection/group",
			"internal/inspection/operation",
			"internal/workspace/operation",
			"internal/workspace/operation/internal/attemptlog",
			"internal/workspace/resource",
			"internal/workspace/internal/inventory",
			"internal/supervisor/infrastructure",
			"internal/remote",
			"internal/remote/intentrecord",
			"internal/remote/observation",
			"internal/remote/cancelintent",
			"internal/remote/payload/bytejournal",
			"internal/remote/payload/capture",
			"internal/remote/payload/collect",
			"internal/remote/payload/inputmanifest",
			"internal/remote/payload/inputs",
			"internal/remote/payload/inputs/binding",
			"internal/remote/payload/retirement",
			"internal/remote/payload/snapshot",
		}},
		{transaction + "RemoveCacheRecord", []string{"internal/remote/observation"}},
		{transaction + "ReplaceSchedulerRetention", []string{"internal/scheduler/host/internal/maintenance"}},
		{transaction + "ReplaceAlertSetting", []string{"internal/alerts/setting"}},
		{directory + "PutContext", []string{
			"internal/taskdir",
			"internal/inspection/operation",
			"internal/remote",
			"internal/remote/internal/controlentry",
			"internal/scheduler/host/internal/journal",
			"internal/supervisor/runnerrepair/internal/receipts",
			"internal/workspace/operation",
			"internal/workspace/resource",
		}},
		{directory + "Put", nil},
	}
}
