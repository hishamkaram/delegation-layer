package schedule

import (
	"github.com/hishamkaram/delegation-layer/internal/app/command"
)

func Actions[P any]() []command.Spec[P] {
	leaf := command.Leaf[P]
	return []command.Spec[P]{
		{Name: "create", Summary: "Save an immutable schedule without launching a task", ExitNotes: "  3 host readiness uncertain or not ready; when saved is true the definition is already saved. Inspect next_action; do not repeat creation.\n", Operands: "", Notes: "\nRequired: --brief FILE, --cwd ABS, --cron RULE, --budget DURATION|unlimited and a provider, --auto or explicit Team/member selection.\nDefinitions are immutable. Saving never starts a scheduler host or provider.\n", Example: []string{"delegate", "schedule", "create", "--provider", "claude:print", "--brief", "/path/review.md", "--cwd", "/path/repository", "--cron", "0 */2 * * *", "--timezone", "Asia/Bangkok", "--budget", "30m", "--json"}},
		leaf("list", "List schedule definitions", ""), leaf("show", "Inspect a schedule definition", "SCHEDULE_ID"), leaf("health", "Inspect per-schedule health and active holds", "SCHEDULE_ID"), leaf("history", "Read bounded occurrence and skip history", "SCHEDULE_ID"), leaf("execution", "Read an occurrence and local task evidence", "TASK_ID"),
		{Name: "pause", Summary: "Pause future admissions without cancelling active work", Operands: "SCHEDULE_ID", Notes: "\nThis changes future scheduling; it does not cancel an admitted task.\n"},
		{Name: "resume", Summary: "Resume future admissions and clear an active hold", Operands: "SCHEDULE_ID", ExitNotes: "  3 host readiness uncertain or not ready; when saved is true resume is already saved. Inspect scheduler/next_action rather than repeating the mutation.\n"},
		{Name: "delete", Summary: "Delete future scheduling without cancelling active work", Operands: "SCHEDULE_ID", Notes: "\nThis changes future scheduling; it does not cancel an admitted task.\n"},
		{Name: "policy", Summary: "Inspect or change schedule quota policy", Children: []command.Spec[P]{leaf("get", "Inspect the current quota policy", "SCHEDULE_ID"), {Name: "set", Summary: "Set explicit quota hold policy", Operands: "SCHEDULE_ID", Notes: "\nRequired: SCHEDULE_ID and at least one of --quota-hold on|off or --quota-max-hold DURATION. Policy changes do not mutate the saved definition.\n", Example: []string{"delegate", "schedule", "policy", "set", "SCHEDULE_ID", "--quota-hold", "on", "--quota-max-hold", "6h", "--json"}}}},
	}
}
