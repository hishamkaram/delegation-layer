package connector

import (
	"errors"
	"flag"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/teamtarget"
)

func registerConnectorFlags(fs *flag.FlagSet, a *commandinput.Values, cancelID *string) {
	c := &a.Connector
	fs.DurationVar(&c.ControlTimeout, "control-timeout", commandinput.DefaultConnectorControlTimeout, "finite public control deadline")
	if a.Command == "result" && c.Action == "save" {
		fs.StringVar(&c.DescriptorFile, "expected-descriptor", "", "expected committed payload descriptor JSON file or - for stdin")
		fs.StringVar(&c.OutputFile, "output", "", "absolute new result file in an existing directory")
		return
	}
	fs.StringVar(&c.ExpectedRoot, "expected-root", "", "expected opaque root context token")
	fs.StringVar(&c.ExpectedProject, "expected-project", "", "expected opaque project context token")
	fs.StringVar(&c.ExpectedProjectSHA256, "expected-project-sha256", "", "SHA-256 of exact saved project token for historical controls")
	fs.StringVar(&c.ExpectedWorkspace, "expected-workspace", "", "expected opaque approved workspace token")
	fs.StringVar(&c.RelativeProject, "relative-project", "", "project selection beneath approved workspace")
	fs.BoolVar(&c.IncludeWorkspaceConstraint, "include-workspace-constraint", false, "include workspace constraints in local receipt projections")
	if a.Command == "status" || a.Command == "context" {
		fs.BoolVar(&c.IncludeExecutionAssurance, "include-execution-assurance", false, "include task-lifetime-assurance-v1 diagnostics")
	}
	if a.Command == "status" {
		fs.BoolVar(&c.ObserveOnly, "observe-only", false, "observe current Native facts without repair or task process effects")
	}
	if a.Command == "context" {
		fs.BoolVar(&c.IncludeNativeFeatures, "include-native-features", false, "include optional compiled Native read and access contracts")
	}
	if a.Command == "dispatch" {
		fs.StringVar(&c.OriginFile, "origin", "", "strict immutable origin JSON file or - for stdin")
		return
	}
	fs.StringVar(&c.OriginFile, "expected-origin", "", "expected immutable origin JSON file or - for stdin")
	if a.Command == "continue" {
		fs.StringVar(&c.SuccessorOriginFile, "origin", "", "fresh successor immutable origin JSON file")
	}
	switch a.Command {
	case "resolve", "status", "collect", "cancel", "result", "continue", "events", "logs", "reply", "steer":
		fs.StringVar(&c.ExpectedSpecSHA256, "expected-spec-sha256", "", "expected immutable Delegate spec digest")
	}
	switch a.Command {
	case "cancel":
		fs.StringVar(cancelID, "id", "", "stable cancellation control ID")
	case "context":
		fs.BoolVar(&c.WorkspaceConstrained, "workspace-constrained", false, "require workspace-constrained connector root feature")
		fs.StringVar(&c.GatewayID, "gateway-id", "", "observe this explicitly registered gateway origin")
		fs.StringVar(&a.Cwd, "cwd", "", "existing canonical project directory")
		fs.BoolVar(&c.OfflineCutoverConfirmed, "offline-cutover-confirmed", false, "attest old writers/frontends are stopped and tasks drained")
	case "resolve":
		fs.BoolVar(&c.ResumeAdmission, "resume-admission", false, "authorize recovery of this existing complete prepared request only")
		fs.BoolVar(&c.FenceIfAbsent, "fence-if-absent", false, "permanently refuse absent task ID")
		fs.BoolVar(&c.FenceUnattributedPartial, "fence-unattributed-partial", false, "explicit LOCAL operator proof for selected unattributed partial ID")
	case "result":
		fs.StringVar(&c.DescriptorFile, "expected-descriptor", "", "expected committed payload descriptor JSON file or - for stdin")
		fs.Int64Var(&c.Offset, "offset", 0, "zero-based byte offset")
		fs.Int64Var(&c.ResultLimit, "limit", 65536, "maximum decoded result range bytes (1..65536)")
	case "origin":
		fs.StringVar(&c.GatewayID, "gateway-id", "", "stable gateway identity")
		fs.StringVar(&c.RecoveryID, "recovery-id", "", "explicit recovery transition identity")
		fs.StringVar(&c.ExpectedGeneration, "expected-generation", "", "prior generation; empty for first registration")
		fs.StringVar(&c.Generation, "generation", "", "fresh admission generation")
		fs.StringVar(&c.CompletenessReceipt, "completeness-receipt", "", "canonical inventory completeness proof")
		fs.StringVar(&c.Cursor, "cursor", "", "prior inventory task cursor")
		fs.IntVar(&c.Limit, "limit", 100, "inventory page limit (1..200)")
	}
}

func Register(fs *flag.FlagSet, a *commandinput.Values, cancelID *string) bool {
	switch a.Command {
	case "dispatch", "cancel", "status", "collect", "continue", "events", "logs", "reply", "steer":
		registerConnectorFlags(fs, a, cancelID)
		return false
	case "context", "resolve", "result", "origin":
		registerConnectorFlags(fs, a, cancelID)
		return true
	default:
		return false
	}
}

func UsesControl(a commandinput.Values) bool {
	if a.Command == "continue" {
		return false
	} // Continuation remains owned by the normal lifecycle admission path.
	switch a.Command {
	case "context", "resolve", "result", "origin":
		return true
	default:
		return a.Connector.ExpectedRoot != ""
	}
}

func ValidateDispatch(a *commandinput.Values) error {
	if a.Connector.ExpectedProjectSHA256 != "" {
		return errors.New("dispatch requires the raw project binding, not a historical project digest")
	}
	if a.Connector.ExpectedSpecSHA256 != "" {
		return errors.New("dispatch does not accept expected spec; use guarded existing resolve")
	}
	if !a.Connector.HasGuards() {
		return nil
	}
	if err := Validate(a, nil); err != nil {
		return err
	}
	if a.Device != "" || a.Auto || a.ResumeTask != "" || a.WorkspaceID != "" || a.Isolation != "" || teamtarget.Requested(*a) != nil {
		return errors.New("connector dispatch requires frozen explicit provider/project and no alternate routing")
	}
	if a.TaskID == "" {
		return errors.New("connector dispatch requires explicit task ID")
	}
	return nil
}
