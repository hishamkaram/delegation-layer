package app

import (
	"errors"
	"flag"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

// ConnectorArguments are requested guard/control values, never authority.
const defaultConnectorControlTimeout = 30 * time.Second

type ConnectorArguments struct {
	ObserveOnly                bool
	IncludeNativeFeatures      bool
	ControlTimeout             time.Duration
	Action                     string
	ExpectedRoot               string
	ExpectedProject            string
	ExpectedProjectSHA256      string
	SuccessorOriginFile        string
	ExpectedWorkspace          string
	RelativeProject            string
	WorkspaceConstrained       bool
	IncludeWorkspaceConstraint bool
	IncludeExecutionAssurance  bool
	OriginFile                 string
	ExpectedSpecSHA256         string
	OutputFile                 string
	DescriptorFile             string
	ResumeAdmission            bool
	FenceIfAbsent              bool
	FenceUnattributedPartial   bool
	OfflineCutoverConfirmed    bool
	GatewayID                  string
	RecoveryID                 string
	ExpectedGeneration         string
	Generation                 string
	CompletenessReceipt        string
	Cursor                     string
	Limit                      int
	Offset                     int64
	ResultLimit                int64
	origin                     *task.GatewayOrigin
	binding                    *task.ConnectorContext
	outputPolicy               connectorOutputPolicy
}

func registerConnectorFlags(fs *flag.FlagSet, a *Arguments) {
	c := &a.Connector
	fs.DurationVar(&c.ControlTimeout, "control-timeout", defaultConnectorControlTimeout, "finite public control deadline")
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
		fs.StringVar(&a.remoteCancelID, "id", "", "stable cancellation control ID")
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

func registerConnectorCommandFlags(fs *flag.FlagSet, a *Arguments) bool {
	switch a.Command {
	case "dispatch", "cancel", "status", "collect", "continue", "events", "logs", "reply", "steer":
		registerConnectorFlags(fs, a)
		return false
	case "context", "resolve", "result", "origin":
		registerConnectorFlags(fs, a)
		return true
	default:
		return false
	}
}

func hasConnectorGuards(c ConnectorArguments) bool {
	return c.ExpectedRoot != "" || c.ExpectedProjectSHA256 != "" || c.SuccessorOriginFile != "" || c.ExpectedProject != "" || c.OriginFile != "" || c.ExpectedSpecSHA256 != "" || c.ExpectedWorkspace != "" || c.RelativeProject != ""
}

func usesConnectorControl(a Arguments) bool {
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

func validateGuardedDispatchArguments(a *Arguments) error {
	if a.Connector.ExpectedProjectSHA256 != "" {
		return errors.New("dispatch requires the raw project binding, not a historical project digest")
	}
	if a.Connector.ExpectedSpecSHA256 != "" {
		return errors.New("dispatch does not accept expected spec; use guarded existing resolve")
	}
	if !hasConnectorGuards(a.Connector) {
		return nil
	}
	if err := validateConnectorArguments(a, nil); err != nil {
		return err
	}
	if a.Device != "" || a.Auto || a.ResumeTask != "" || a.WorkspaceID != "" || a.Isolation != "" || requestedTeamTarget(*a) != nil {
		return errors.New("connector dispatch requires frozen explicit provider/project and no alternate routing")
	}
	if a.TaskID == "" {
		return errors.New("connector dispatch requires explicit task ID")
	}
	return nil
}

func connectorWorkspace(c ConnectorArguments) *task.WorkspaceConstraint {
	if c.ExpectedWorkspace == "" && c.RelativeProject == "" {
		return nil
	}
	return &task.WorkspaceConstraint{Token: c.ExpectedWorkspace, RelativeProject: c.RelativeProject}
}

func validateConnectorArguments(a *Arguments, positional []string) error {
	if len(a.Connector.ExpectedProject) > task.MaxControlRecordSize {
		return task.ErrControlRecordTooBig
	}
	if err := connectorWorkspace(a.Connector).Validate(); err != nil {
		return err
	}
	if a.Connector.OriginFile == "-" && a.Connector.DescriptorFile == "-" {
		return errors.New("origin and descriptor cannot both consume stdin")
	}
	switch a.Command {
	case "context":
		return validateConnectorContextArguments(*a, positional)
	case "origin":
		return validateConnectorOriginArguments(*a, positional)
	case "resolve", "result":
		if len(positional) != 1 {
			return errors.New("exactly one local task ID is required")
		}
		a.TaskID = positional[0]
		if err := task.ValidateTaskID(a.TaskID); err != nil {
			return err
		}
	}
	if err := validateConnectorResolveAction(a.Connector); err != nil {
		return err
	}
	if a.Connector.FenceUnattributedPartial {
		if a.Connector.ExpectedSpecSHA256 != "" {
			return task.ValidateSHA256(a.Connector.ExpectedSpecSHA256)
		}
		return nil
	}
	if err := validateConnectorGuardFields(*a); err != nil {
		return err
	}
	if a.Command == "result" {
		return validateConnectorResultArguments(a.Connector)
	}
	return nil
}

func validateConnectorContextSelection(a Arguments) error {
	if a.Connector.IncludeNativeFeatures && a.Connector.Action != "inspect" {
		return errors.New("native feature projection applies only to context inspect")
	}
	if a.Connector.IncludeExecutionAssurance && a.Connector.Action != "inspect" {
		return errors.New("execution assurance capability applies only to context inspect")
	}
	if a.Cwd != "" && (a.Connector.Action != "inspect" || connectorWorkspace(a.Connector) != nil) {
		return errors.New("context cwd requires plain project inspection; workspace inspection uses relative-project")
	}
	if a.Connector.WorkspaceConstrained && a.Connector.Action == "inspect" {
		return errors.New("workspace-constrained requires initialize or explicit enable-connector")
	}
	if connectorWorkspace(a.Connector) != nil && a.Connector.Action != "inspect" {
		return errors.New("workspace selection only applies to inspection")
	}
	return nil
}

func validateConnectorContextArguments(a Arguments, positional []string) error {
	if err := validateConnectorContextSelection(a); err != nil {
		return err
	}
	if a.Connector.ExpectedRoot != "" || a.Connector.ExpectedProject != "" || a.Connector.ExpectedProjectSHA256 != "" || a.Connector.OriginFile != "" {
		return errors.New("context does not accept task context or origin guards")
	}
	if a.Connector.Action != "inspect" && a.Connector.Action != "enable-connector" && a.Connector.Action != "initialize" {
		return errors.New("context requires inspect, initialize or enable-connector")
	}
	if a.Cwd != "" && !filepath.IsAbs(a.Cwd) {
		return errors.New("context cwd must be absolute")
	}
	if a.Connector.GatewayID != "" {
		if err := task.ValidateConnectorID(a.Connector.GatewayID); err != nil {
			return err
		}
	}
	return validateNoPositional("context", positional)
}

func validateConnectorOriginArguments(a Arguments, positional []string) error {
	c := a.Connector
	if c.ExpectedProject != "" || c.ExpectedProjectSHA256 != "" || c.OriginFile != "" || connectorWorkspace(c) != nil {
		return errors.New("origin does not accept task project or origin guards")
	}
	if c.Action != "barrier" && c.Action != "inventory" && c.Action != "reopen" {
		return errors.New("origin requires barrier, inventory or reopen")
	}
	if err := task.ValidateConnectorID(c.GatewayID); err != nil {
		return err
	}
	if err := task.ValidateConnectorID(c.Generation); err != nil {
		return err
	}
	if c.ExpectedRoot == "" {
		return errors.New("origin requires expected root context")
	}
	return validateNoPositional("origin", positional)
}

func validateConnectorResolveAction(c ConnectorArguments) error {
	if c.ResumeAdmission && c.ExpectedProjectSHA256 != "" {
		return errors.New("admission recovery requires a raw live project binding")
	}
	actions := 0
	for _, selected := range []bool{c.ResumeAdmission, c.FenceIfAbsent, c.FenceUnattributedPartial} {
		if selected {
			actions++
		}
	}
	if actions > 1 {
		return errors.New("choose one explicit resolve action")
	}
	if c.ResumeAdmission && c.ExpectedSpecSHA256 == "" {
		return errors.New("existing recovery requires expected spec digest")
	}
	if c.FenceUnattributedPartial && (c.ExpectedRoot == "" || c.ExpectedProject == "" || c.OriginFile != "") {
		return errors.New("unattributed partial proof requires root/project guards and no guessed origin")
	}
	return nil
}

func validateConnectorResultArguments(c ConnectorArguments) error {
	if c.Action == "save" {
		if hasConnectorGuards(c) {
			return errors.New("result save does not accept connector guards")
		}
		if c.DescriptorFile == "" || !filepath.IsAbs(c.OutputFile) || filepath.Clean(c.OutputFile) != c.OutputFile || filepath.Base(c.OutputFile) == "." || c.OutputFile == string(filepath.Separator) {
			return errors.New("result save requires expected descriptor and an absolute clean output file path")
		}
		return nil
	}
	if c.Action != "read" || c.DescriptorFile == "" || c.Offset < 0 || c.ResultLimit < 1 || c.ResultLimit > 65536 {
		return errors.New("result read requires expected descriptor, nonnegative offset and limit 1..65536")
	}
	return nil
}

func validateConnectorGuardFields(a Arguments) error {
	required := a.Command == "resolve" || a.Command == "dispatch"
	if !required && !hasConnectorGuards(a.Connector) {
		return nil
	}
	if a.Connector.ExpectedProject != "" && a.Connector.ExpectedProjectSHA256 != "" {
		return errors.New("choose raw project or project digest guard")
	}
	if a.Connector.ExpectedProjectSHA256 != "" {
		if err := task.ValidateSHA256(a.Connector.ExpectedProjectSHA256); err != nil {
			return err
		}
	}
	if a.Connector.ExpectedRoot == "" || (a.Connector.ExpectedProject == "" && a.Connector.ExpectedProjectSHA256 == "") || a.Connector.OriginFile == "" {
		return errors.New("guarded task controls require expected root, project and immutable origin together")
	}
	if a.Connector.ExpectedSpecSHA256 != "" {
		return task.ValidateSHA256(a.Connector.ExpectedSpecSHA256)
	}
	return nil
}
