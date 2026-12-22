// Package input validates requested Gateway operations before dispatch.
package input

import (
	"errors"
	"flag"
	"net/url"
	"path/filepath"

	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

// Arguments are requested choices; parsing grants no local or remote authority.
type Arguments struct {
	Action                       string
	AccessAction                 string
	AccessMode                   string
	AdoptUnrestricted            bool
	WorkspaceAction              string
	ServiceAction                string
	GatewayURL                   string
	Profile                      string
	DeviceName                   string
	PrivateCA                    string
	Headless                     bool
	Foreground                   bool
	Revoke                       bool
	TokenFile                    string
	Replace                      bool
	Directory                    string
	Alias                        string
	WorkspaceID                  string
	ExpectedRevision             uint64
	ObserveInvocation            bool
	ObserveProgress              bool
	ResumeRetainedCurrent        bool
	Preview                      bool
	AcceptExecutionPolicyRemoval bool
	ConfirmContext               string
	OfflineConfirmed             bool
	GUIUpgradeRequest            string
	HandoffOperation             string
}

// ServeArgs preserves the exact operation across both foreground re-entry
// and login recovery. Ordinary starts carry no handoff authority.
func ServeArgs(root, profile, operation string) []string {
	args := []string{"--root", root, "gateway", "serve", "--profile", profile}
	if operation != "" {
		args = append(args, "--gateway-handoff="+operation)
	}
	return args
}

func RegisterFlags(fs *flag.FlagSet, a *Arguments) {
	fs.StringVar(&a.Profile, "profile", "", "explicit private Gateway profile directory (default: selected Native root/gateway)")
	switch a.Action {
	case "serve":
		fs.Func("gateway-handoff", "private Gateway handoff operation", func(value string) error {
			id, err := infraupgrade.ParseUpgradeOperationID(value)
			if err != nil || a.HandoffOperation != "" {
				return errors.New("invalid gateway handoff operation")
			}
			a.HandoffOperation = string(id)
			return nil
		})
	case "connect":
		fs.StringVar(&a.AccessMode, "access-mode", "", "filesystem/cwd access for a new profile: unrestricted (default) or workspaces; reconnect preserves omission")
		fs.StringVar(&a.DeviceName, "name", "", "device display name (default: local hostname)")
		fs.StringVar(&a.PrivateCA, "ca", "", "explicit private HTTPS CA file")
		fs.BoolVar(&a.Headless, "headless", false, "print the same Device Flow challenge without opening a browser")
		fs.BoolVar(&a.Foreground, "foreground", false, "serve in this terminal after enrollment instead of installing a user service")
		fs.StringVar(&a.TokenFile, "token-file", "", "unattended enrollment token JSON file, or - for stdin")
		fs.BoolVar(&a.Replace, "replace", false, "explicit credential replacement for this same selected profile")
	case "upgrade":
		fs.StringVar(&a.GUIUpgradeRequest, "gui-upgrade-request", "", "private fixed-purpose GUI upgrade request locator")
		fs.BoolVar(&a.ResumeRetainedCurrent, "resume-retained-current", false, "resume only the retained GUI target with current readiness and no new Native operation; requires acceptance")
		fs.BoolVar(&a.ObserveProgress, "observe-progress", false, "observe retained GUI journal progress facts; requires --preview")
		fs.BoolVar(&a.ObserveInvocation, "observe-invocation", false, "observe retained GUI invocation installation facts; requires --preview")
		fs.BoolVar(&a.Preview, "preview", false, "preview profile and installed executable handoff without mutation")
		fs.BoolVar(&a.AcceptExecutionPolicyRemoval, "accept-execution-policy-removal", false, "explicitly remove saved execution policy and hand this profile to the current installed binary")
	case "disconnect":
		fs.BoolVar(&a.Revoke, "revoke", false, "after confirmed local connector stop, request fresh login to revoke this device credential")
		fs.BoolVar(&a.Headless, "headless", false, "print the revocation login challenge without opening a browser; requires --revoke")
	case "repair-context":
		fs.StringVar(&a.ConfirmContext, "confirm", "", "confirm the exact reconciliation challenge returned by a passive prepare")
		fs.BoolVar(&a.OfflineConfirmed, "offline-cutover-confirmed", false, "attest this is the intended original root, no other live copy exists, and incompatible writers and frontends are stopped")
	case "access":
		if a.AccessAction == "migrate" {
			fs.BoolVar(&a.AdoptUnrestricted, "adopt-unrestricted", false, "explicitly adopt unrestricted access while migrating the saved profile")
			fs.BoolVar(&a.AcceptExecutionPolicyRemoval, "accept-execution-policy-removal", false, "accept removal of obsolete saved execution policy during profile migration")
		}
	case "workspace":
		switch a.WorkspaceAction {
		case "allow":
			fs.StringVar(&a.Alias, "alias", "", "explicit workspace alias (default: valid directory basename)")
		case "update":
			fs.StringVar(&a.Alias, "alias", "", "new alias for the same immutable workspace")
			fs.Uint64Var(&a.ExpectedRevision, "expected-revision", 0, "current workspace revision")
		case "remove":
			fs.Uint64Var(&a.ExpectedRevision, "expected-revision", 0, "current workspace revision")
		}
	}
}

func (a *Arguments) Validate(positional []string) error {
	if a.GUIUpgradeRequest != "" && a.Action != "upgrade" {
		return errors.New("private GUI upgrade locator requires upgrade")
	}
	if a.Profile != "" && !filepath.IsAbs(a.Profile) {
		return errors.New("gateway profile must be absolute")
	}
	switch a.Action {
	case "connect":
		return a.validateConnect(positional)
	case "repair-context":
		return a.validateContextRepair(positional)
	case "upgrade":
		return a.validateUpgrade(positional)
	case "status", "doctor", "disconnect", "serve", "service":
		return a.validateSavedProfile(positional)
	case "workspace":
		return a.validateWorkspace(positional)
	case "access":
		return a.validateAccess(positional)
	default:
		return errors.New("unknown gateway action")
	}
}

func (a *Arguments) validateUpgrade(positional []string) error {
	if err := a.ValidateResumeRetainedCurrent(); err != nil {
		return err
	}
	if a.ObserveInvocation && a.ObserveProgress {
		return errors.New("observe-invocation and observe-progress are mutually exclusive")
	}
	if a.ObservesGUIFacts() && (!a.Preview || a.AcceptExecutionPolicyRemoval || a.GUIUpgradeRequest != "") {
		return errors.New("GUI observation requires preview without acceptance or a private GUI locator")
	}
	if a.GUIUpgradeRequest != "" && (!filepath.IsAbs(a.GUIUpgradeRequest) || !a.AcceptExecutionPolicyRemoval || a.Preview) {
		return errors.New("invalid private GUI upgrade invocation")
	}
	if len(positional) != 0 || a.Preview == a.AcceptExecutionPolicyRemoval {
		return errors.New("gateway upgrade requires exactly one of --preview or --accept-execution-policy-removal, with no operands")
	}
	return nil
}

func (a *Arguments) validateContextRepair(positional []string) error {
	if len(positional) != 0 || a.OfflineConfirmed && a.ConfirmContext == "" {
		return errors.New("gateway repair-context accepts no operands; offline-cutover-confirmed requires confirm")
	}
	if a.ConfirmContext != "" && !a.OfflineConfirmed {
		return errors.New("gateway repair-context confirmation requires offline-cutover-confirmed")
	}
	if a.ConfirmContext != "" {
		return taskdigest.ValidateSHA256(a.ConfirmContext)
	}
	return nil
}

func (a *Arguments) validateConnect(positional []string) error {
	if a.AccessMode != "" {
		if err := validateAccessMode(a.AccessMode); err != nil {
			return err
		}
	}
	if len(positional) != 1 {
		return errors.New("gateway connect requires one HTTPS Gateway URL")
	}
	a.GatewayURL = positional[0]
	return validGatewayURL(a.GatewayURL)
}

func (a *Arguments) validateSavedProfile(positional []string) error {
	if len(positional) != 0 {
		return errors.New("gateway observation/disconnect does not accept positional arguments")
	}
	if a.Action == "disconnect" && a.Headless && !a.Revoke {
		return errors.New("gateway disconnect --headless requires --revoke")
	}
	if a.Action == "service" {
		return a.validateServiceAction()
	}
	return nil
}

func (a *Arguments) validateServiceAction() error {
	switch a.ServiceAction {
	case "install", "start", "stop", "status", "uninstall":
		return nil
	default:
		return errors.New("unknown gateway service action")
	}
}

func (a *Arguments) validateWorkspace(positional []string) error {
	switch a.WorkspaceAction {
	case "list":
		if len(positional) != 0 {
			return errors.New("gateway workspace list does not accept positional arguments")
		}
	case "allow":
		if len(positional) != 1 {
			return errors.New("gateway workspace allow requires one existing local directory")
		}
		a.Directory = positional[0]
	case "update", "remove":
		if len(positional) != 1 || a.ExpectedRevision == 0 {
			return errors.New("gateway workspace update/remove requires an ID and expected-revision")
		}
		a.WorkspaceID = positional[0]
		if a.WorkspaceAction == "update" && a.Alias == "" {
			return errors.New("gateway workspace update requires an alias")
		}
	default:
		return errors.New("unknown gateway workspace action")
	}
	return nil
}

func validGatewayURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || u.RawPath != "" || (u.Path != "" && u.Path != "/") {
		return errors.New("gateway URL must be a plain HTTPS origin")
	}
	return nil
}

// ObservesGUIFacts is the shared passive-mode selection for validation/dispatch.
func (a Arguments) ObservesGUIFacts() bool { return a.ObserveInvocation || a.ObserveProgress }

func (a Arguments) ValidateResumeRetainedCurrent() error {
	if a.ResumeRetainedCurrent && (!a.AcceptExecutionPolicyRemoval || a.Preview || a.ObservesGUIFacts() || a.GUIUpgradeRequest != "") {
		return errors.New("resume-retained-current requires acceptance without preview, observation or a private GUI locator")
	}
	return nil
}
