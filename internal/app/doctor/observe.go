package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	admissionstatic "github.com/hishamkaram/delegation-layer/internal/admission/static"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	installedbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/binding"
	installedbundle "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/bundle"
	installedrole "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/role"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	capabilityview "github.com/hishamkaram/delegation-layer/internal/app/capability"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"

	"github.com/hishamkaram/delegation-layer/internal/config"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	providerrefusal "github.com/hishamkaram/delegation-layer/internal/provider/refusal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	schedulestorage "github.com/hishamkaram/delegation-layer/internal/scheduler/storage"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootrefusal"
)

// Report owns only ephemeral observations. Installation, persisted binding,
// and provider configuration remain authoritative in their existing owners.
// Consumers must not infer launch compatibility or authentication from this report.
type Report struct {
	SchemaVersion int          `json:"schema_version"`
	Command       string       `json:"command"`
	Root          Root         `json:"root"`
	Installation  Installation `json:"installation"`
	Supervisor    Supervisor   `json:"supervisor"`
	Scheduler     Scheduler    `json:"scheduler"`
	Provider      *Provider    `json:"provider,omitempty"`
	Issues        []Issue      `json:"issues"`
}

// Scheduler is advisory; its issues never change doctor exit policy.
type Scheduler struct {
	Compatibility schedulestorage.Compatibility `json:"compatibility"`
	Verification  string                        `json:"verification"`
	Issues        []Issue                       `json:"issues"`
}

type Root struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}
type Installation struct {
	Scope         string          `json:"scope"`
	Verification  string          `json:"verification"`
	Compatibility string          `json:"compatibility"`
	Status        string          `json:"status"`
	Roles         map[string]Role `json:"roles"`
}
type Role struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}
type Supervisor struct {
	InstallationBinding *installedbinding.BindingObservation `json:"installation_binding,omitempty"`
	Binding             string                               `json:"binding"`
	Liveness            string                               `json:"liveness"`
	ActiveWork          string                               `json:"active_work"`
}
type Provider struct {
	ID             string `json:"id"`
	Status         string `json:"status"`
	Executable     string `json:"executable"`
	Authentication string `json:"authentication"`
	Verification   string `json:"verification"`
}
type Issue struct {
	Code     string `json:"code"`
	Area     string `json:"area"`
	NextStep string `json:"next_step"`
}

func Write(report Report, code int, asJSON bool, stdout, stderr io.Writer) int {
	var err error
	if asJSON {
		data, encodeErr := json.Marshal(report)
		if encodeErr != nil {
			return commandoutput.ProviderError(stderr, encodeErr)
		}
		if len(data)+1 > commandoutput.MaxJSONResponseBytes {
			return commandoutput.ProviderError(stderr, commandoutput.ErrJSONResponseTooLarge)
		}
		if err = commandoutput.WriteAll(stdout, append(data, '\n')); err != nil {
			return 1
		}
	} else {
		if err = writeDoctorHuman(stdout, report); err != nil {
			return 1
		}
	}
	return code
}

func Observe(root, provider, self string, selfErr error, registry func() predicate.Registry, preflight func(string) (admissionstatic.PreflightResult, error)) (Report, int) {
	report := Report{
		SchemaVersion: 1, Command: "doctor", Issues: []Issue{},
		Installation: Installation{Scope: "installation_bundle", Verification: "filesystem_metadata", Compatibility: "not_checked", Status: "observed", Roles: map[string]Role{}},
		Supervisor:   Supervisor{Binding: "observation_incomplete", Liveness: "not_checked", ActiveWork: "unknown"},
	}
	observation := doctorObservation{report: report}
	observation.installation(self, selfErr)
	observation.root(root, registry)
	observation.scheduler(registry)
	if provider != "" {
		observation.provider(provider, preflight)
	}
	return observation.report, observation.code
}

type doctorObservation struct {
	selectedSupervisor installation.SupervisorPairMetadata
	report             Report
	code               int
}

func (o *doctorObservation) issue(area, reason, next string, incomplete bool) {
	o.report.Issues = append(o.report.Issues, Issue{Code: reason, Area: area, NextStep: next})
	if incomplete {
		o.code = 1
	} else if o.code == 0 {
		o.code = 2
	}
}

func (o *doctorObservation) installation(self string, selfErr error) {
	report := &o.report
	if selfErr != nil {
		o.selectedSupervisor = installation.SupervisorPairMetadata{Client: installedrole.BundleRole{Err: selfErr}, Daemon: installedrole.BundleRole{Err: selfErr}, SelectionError: selfErr}
		report.Installation.Status = "observation_incomplete"
		for _, name := range []string{"delegate", "delegate_run", "pueue", "pueued"} {
			report.Installation.Roles[name] = Role{Status: "observation_incomplete"}
		}
		o.issue("installation", "observation_incomplete", "Retry from the selected installed Delegate executable.", true)
	} else {
		roles := installedbundle.ObserveBundle(self)
		o.selectedSupervisor = installation.SupervisorPairMetadata{Client: roles["pueue"], Daemon: roles["pueued"]}
		for _, name := range []string{"delegate", "delegate_run", "pueue", "pueued"} {
			role := roles[name]
			status := installedbundle.BundleRoleStatus(role.Err)
			report.Installation.Roles[name] = Role{Path: role.Path, Status: status}
			if status == "available" {
				continue
			}
			incomplete := status == "observation_incomplete"
			if incomplete {
				report.Installation.Status = "observation_incomplete"
			} else if report.Installation.Status != "observation_incomplete" {
				report.Installation.Status = "blocked"
			}
			o.issue(name, "installation_unavailable", "Inspect the selected installation permissions and restore missing or unusable roles using its original installation method.", incomplete)
		}
	}
}

func (o *doctorObservation) root(requested string, registry func() predicate.Registry) {
	report := &o.report
	var recorded *supervisorref.SupervisorRef
	var recordErr error
	defer func() {
		observation := installedbinding.ObserveSupervisorBinding(installedbinding.BindingLoadedBundle, o.selectedSupervisor, recorded, recordErr)
		report.Supervisor.InstallationBinding = &observation
		if observation.HandoffAdvised() {
			o.issue("supervisor", "supervisor_installation_differs", "Run delegate supervisor ensure-owner --json with the same state root to inspect the installed pair handoff; metadata does not prove daemon termination.", false)
		}
	}()
	root, err := taskstatepath.ResolveRoot(requested)
	report.Root = Root{Path: root, Status: "observation_incomplete"}
	if err != nil {
		recordErr = err
		o.issue("root", "observation_incomplete", "Check the absolute state root and its parent directory permissions.", true)
	} else if info, statErr := os.Stat(root); errors.Is(statErr, os.ErrNotExist) {
		report.Root.Status = "not_initialized"
		report.Supervisor.Binding = "not_initialized"
	} else if statErr != nil || !info.IsDir() {
		recordErr = prooferr.Classify(task.ErrEvidenceFault, statErr)
		o.issue("root", "observation_incomplete", "Check that the selected state root is an accessible directory.", true)
	} else {
		report.Root.Status = "present"
		o.openRoot(root, registry)
		binding, found, bindingErr := bindingrecord.Read(root)
		recordErr = bindingErr
		switch {
		case bindingErr != nil:
			o.issue("supervisor", "observation_incomplete", "Inspect the persisted private supervisor binding before using this state root.", true)
		case found:
			recorded = &binding
			report.Supervisor.Binding = "present"
		default:
			report.Supervisor.Binding = "binding_absent"
		}
	}
}

// openRoot opens the root the way every task command does, and reads the
// folders that supervisor commands list, so doctor cannot call a root healthy
// that those commands refuse. It writes nothing.
func (o *doctorObservation) openRoot(root string, registry func() predicate.Registry) {
	var listingErr error
	reader, err := taskdir.OpenReadOnlyStoreContext(context.Background(), root, registry())
	if err == nil {
		listingErr = reader.CheckListingsContext(context.Background())
		err = reader.Close()
	}
	refused := rootrefusal.Of(err)
	switch {
	case err == nil, refused != nil && refused.ReasonCode == rootrefusal.NotInitialized:
		// A dispatch initializes an existing directory; nothing needs repair.
	case refused != nil:
		o.issue("root", refused.ReasonCode, refused.Error(), false)
	default:
		o.report.Root.Status = "observation_incomplete"
		o.issue("root", "observation_incomplete", "Delegate could not finish opening the selected state root. Check its disk and permissions, then run doctor again; if it repeats, report this issue.", true)
	}
	o.listings(listingErr)
}

// listings reports a folder of the root that could not be listed. The root
// itself opened, so the other observations still apply.
func (o *doctorObservation) listings(err error) {
	if err == nil {
		return
	}
	refused := entryrefusal.Of(err)
	if refused == nil {
		refused = rootrefusal.Of(err)
	}
	if refused != nil {
		o.issue("root", refused.ReasonCode, refused.Error(), false)
		return
	}
	next := "Delegate could not read the folders of the selected state root. Check its disk and permissions, then run doctor again; if it repeats, report this issue."
	if errors.Is(err, task.ErrLockBusy) {
		next = "Another Delegate command holds the selected state root. Run doctor again when it has finished."
	}
	o.issue("root", "observation_incomplete", next, true)
}

func (o *doctorObservation) provider(provider string, preflight func(string) (admissionstatic.PreflightResult, error)) {
	report := &o.report
	root := report.Root.Path
	report.Provider = &Provider{ID: provider, Status: "blocked", Authentication: "unknown", Verification: "static_preflight"}
	if root == "" {
		report.Provider.Status = "observation_incomplete"
	} else {
		observed, providerErr := preflight(root)
		report.Provider.Executable = observed.ProviderExecutable
		if providerErr == nil {
			report.Provider.Status = "static_ready"
		} else {
			incomplete := doctorIncomplete(providerErr)
			if incomplete {
				report.Provider.Status = "observation_incomplete"
			}
			reason := capabilityview.PreflightRejection(observed, providerErr)
			o.issue("provider", reason, doctorProviderNextStep(reason), incomplete)
		}
	}
}

func Preflight(provider, cwd string, requested taskrequest.TaskConfig, root string, options func() admissionstatic.StaticOptions) (admissionstatic.PreflightResult, error) {
	_, cwd, err := config.ValidateDirectories(root, cwd)
	if err != nil {
		return admissionstatic.PreflightResult{}, err
	}

	// Doctor models a static inspection, never an admitted provider task. Its
	// hypothetical request uses the existing auxiliary inspection bound.
	requested.Budget = inspectioncontract.AdmissionTimeout.String()
	request, err := admissionrequest.BuildRequest(strings.Repeat("0", 32), strings.Repeat("1", 32), provider, cwd, requested, []byte("doctor"), nil)
	if err != nil {
		return admissionstatic.PreflightResult{}, err
	}
	return admissionstatic.Preflight(options(), root, request)
}

func doctorIncomplete(err error) bool {
	return prooferr.AnyErrorNode(err, func(node error) bool {
		var pathErr *os.PathError
		if errors.As(node, &pathErr) && !task.RecordAbsent(pathErr.Err) {
			return true
		}
		var syntaxErr *json.SyntaxError
		var typeErr *json.UnmarshalTypeError
		return errors.As(node, &syntaxErr) || errors.As(node, &typeErr) || errors.Is(node, io.ErrUnexpectedEOF) || errors.Is(node, io.EOF)
	})
}

// AllIssues derives renderer order without exposing the report's backing slices.
func (r Report) AllIssues() []Issue {
	issues := make([]Issue, 0, len(r.Scheduler.Issues)+len(r.Issues))
	issues = append(issues, r.Scheduler.Issues...)
	return append(issues, r.Issues...)
}

func writeDoctorHuman(w io.Writer, report Report) error {
	var output strings.Builder
	fmt.Fprintf(&output, "doctor: installation=%s compatibility=%s\nroot=%s status=%s\nsupervisor binding=%s liveness=%s active_work=%s\n", report.Installation.Status, report.Installation.Compatibility, report.Root.Path, report.Root.Status, report.Supervisor.Binding, report.Supervisor.Liveness, report.Supervisor.ActiveWork)
	if binding := report.Supervisor.InstallationBinding; binding != nil {
		fmt.Fprintf(&output, "supervisor installation_binding=%s scope=%s verification=%s\n", binding.Relation, binding.Scope, binding.Verification)
	}
	for _, name := range []string{"delegate", "delegate_run", "pueue", "pueued"} {
		role := report.Installation.Roles[name]
		fmt.Fprintf(&output, "%s=%s path=%s\n", name, role.Status, role.Path)
	}
	if report.Provider != nil {
		fmt.Fprintf(&output, "provider=%s status=%s authentication=%s\n", report.Provider.ID, report.Provider.Status, report.Provider.Authentication)
	}
	fmt.Fprintf(&output, "scheduler compatibility=%s verification=%s\n", report.Scheduler.Compatibility, report.Scheduler.Verification)
	for _, issue := range report.AllIssues() {
		fmt.Fprintf(&output, "%s: %s; %s\n", issue.Area, issue.Code, issue.NextStep)
	}
	return commandoutput.WriteAll(w, []byte(output.String()))
}

func doctorProviderNextStep(reason string) string {
	switch reason {
	case "authentication_unavailable":
		return "Sign in using the selected provider CLI native login flow, then rerun doctor; live authentication remains unknown."
	case providerrefusal.StatePlacementRejected:
		return "Use a workspace outside the state root that does not contain it, or run doctor directly with --root selecting a state root outside the provider workspace and all provider writable directories."
	default:
		return "Check the selected provider installation, workspace and required provider options; live authentication remains unknown."
	}
}

func (o *doctorObservation) scheduler(registry func() predicate.Registry) {
	compatibility := schedulestorage.CompatibilityObservationIncomplete
	if o.report.Root.Path != "" && o.report.Root.Status != "observation_incomplete" {
		compatibility = schedulestorage.ObserveCompatibility(context.Background(), o.report.Root.Path, registry())
	}
	observed := Scheduler{Compatibility: compatibility, Verification: "read_only", Issues: []Issue{}}
	var next string
	switch compatibility {
	case schedulestorage.CompatibilityAbsent, schedulestorage.CompatibilityCompatible:
	case schedulestorage.CompatibilityMigrationRequired:
		next = "Use a compatible Delegate scheduler owner to migrate this database before using scheduler commands."
	case schedulestorage.CompatibilityNewerSchema:
		next = "Use a Delegate build that supports this scheduler database; downgrading does not reverse migrations."
	case schedulestorage.CompatibilityIncompatible:
		next = "Inspect the scheduler database identity, schema and journal mode with its owning Delegate installation; doctor does not repair it."
	case schedulestorage.CompatibilityObservationIncomplete:
		next = "Retry when scheduler metadata is accessible and no recovery or exclusive writer blocks this read; doctor does not recover journals."
	}
	if next != "" {
		observed.Issues = append(observed.Issues, Issue{Area: "scheduler", Code: string(compatibility), NextStep: next})
	}
	o.report.Scheduler = observed
}
