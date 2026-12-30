package taskdir

// SchedulerRetentionName is the only mutable scheduler host record. The
// host's generations, handover and stop evidence remain create-once.
const SchedulerRetentionName = "retention.json"

// ReplaceSchedulerRetention commits the H owner's checkpoint.
func (tx *ControlTransaction) ReplaceSchedulerRetention(record any) error {
	return tx.rewrite(schedulerHostDirectory, SchedulerRetentionName, record)
}
