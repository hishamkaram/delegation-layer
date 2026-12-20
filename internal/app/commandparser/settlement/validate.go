package settlement

import (
	"errors"
	"flag"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func Validate(a *commandinput.Values, positional []string) error {
	if a.SettlementKind != "" && a.SettlementKind != "task" && a.SettlementKind != "inspection" {
		return errors.New("settle --kind must be task or inspection")
	}
	if len(positional) != 1 || a.SettlementPrepare == (a.SettlementConfirm != "") {
		return errors.New("settle requires one local task ID and exactly one of --prepare or --confirm CHALLENGE")
	}
	a.TaskID = positional[0]
	if err := recordid.ValidateTaskID(a.TaskID); err != nil {
		return err
	}
	if a.SettlementConfirm != "" {
		return taskdigest.ValidateSHA256(a.SettlementConfirm)
	}
	return nil
}

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	fs.StringVar(&a.SettlementKind, "kind", "task", "local maintenance target: task or inspection")
	fs.BoolVar(&a.SettlementPrepare, "prepare", false, "prepare an exact maintenance-only challenge without changing task state")
	fs.StringVar(&a.SettlementConfirm, "confirm", "", "explicit human approval of the exact reviewed challenge")
}
