package modeldiscovery

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"

	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/exitcode"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Response is an advisory observation, never an admission allowlist.
type Response struct {
	SchemaVersion int    `json:"schema_version"`
	Command       string `json:"command"`
	Provider      string `json:"provider"`
	ObservedAt    string `json:"observed_at"`
	providermodels.ModelCatalog
	// Failure and Error describe an operational discovery failure. They project
	// dispatchfailure.Classify and its fixed public message, never the raw cause.
	Failure *failureview.Failure `json:"failure,omitempty"`
	Error   string               `json:"error,omitempty"`
}

func Write(stdout io.Writer, asJSON bool, response Response, errorCode int) int {
	catalog := response.ModelCatalog
	data, err := json.Marshal(response)
	if err != nil || len(data)+1 > commandoutput.MaxJSONResponseBytes {
		return 1
	}
	if asJSON {
		_, err = fmt.Fprintln(stdout, string(data))
	} else {
		err = writeModelsHuman(stdout, response)
	}
	if err != nil {
		return 1
	}
	if errorCode == 2 {
		return 2
	}
	switch catalog.Status {
	case "available", "partial":
		return 0
	case "blocked", "unavailable":
		return 2
	default:
		return 1
	}
}

func Project(providerID string, catalog providermodels.ModelCatalog, err error) (Response, int) {
	errorCode := 0
	var failure *failureview.Failure
	var publicError string
	if err != nil {
		operational := dispatchfailure.Classify(err, "not_created")
		failure = &operational
		publicError = modelDiscoveryPublicError(err, operational)
		catalog, errorCode = modelDiscoveryFailureCatalog(err, operational)
	}
	response := Response{SchemaVersion: commandoutput.SchemaVersion, Command: "models", Provider: providerID, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), ModelCatalog: catalog, Failure: failure, Error: publicError}
	return response, errorCode
}

// modelDiscoveryFailureCatalog keeps a supervisor safety refusal distinct from
// a provider-model failure. It reuses dispatch's canonical failure
// classification so a new supervisor code cannot silently acquire a second
// lifecycle policy here. The caller derives the failure once and passes it in,
// so the catalog and the response projection share one classification.
func modelDiscoveryFailureCatalog(err error, failure failureview.Failure) (providermodels.ModelCatalog, int) {
	errorCode := exitcode.Classify(err, 1)
	catalog := providermodels.ModelCatalog{Status: "failed", ReasonCode: "discovery_failed", Source: "none", Models: []providermodels.ModelInfo{}}
	// A missing provider or supervisor executable is unavailable, whatever
	// configuration fault wraps it.
	if prooferr.DecisionIs(err, os.ErrNotExist) || errors.Is(err, exec.ErrNotFound) || errors.Is(err, providercontract.ErrProfileUnavailable) {
		catalog.Status, catalog.ReasonCode = "unavailable", "discovery_unavailable"
	}
	if prooferr.DecisionIs(err, inspectioncontract.ErrAdmissionExpired) {
		catalog.ReasonCode = "discovery_timeout"
	}

	switch failure.Code {
	case "supervisor_migration_blocked", "supervisor_migration_unsupported", "supervisor_upgrade_required":
		catalog.Status = "blocked"
		catalog.ReasonCode = failure.Code
		errorCode = 2
	}
	return catalog, errorCode
}

// modelDiscoveryPublicError mirrors dispatch's public error text: a fixed
// message per failure code, extended only by a fixed supervisor reason detail.
func modelDiscoveryPublicError(err error, failure failureview.Failure) string {
	message := failureview.Message(failure.Code)
	if failure.ReasonCode != "" {
		message = supervisorfailure.Public(message, err).Error()
	}
	return message
}

func writeModelsHuman(out io.Writer, response Response) error {
	if _, err := fmt.Fprintf(out, "%s: %s (%s)\n", response.Provider, response.Status, response.ReasonCode); err != nil {
		return err
	}
	if response.Failure != nil {
		if err := writeModelsFailureHuman(out, response); err != nil {
			return err
		}
	} else if response.Status == "failed" && response.ReasonCode == "native_command_failed" {
		if _, err := fmt.Fprintf(out, "Model discovery command (%s) started and returned an unsuccessful process result. The child exit and cause are unavailable.\n", response.Source); err != nil {
			return err
		}
	}
	for _, model := range response.Models {
		if _, err := fmt.Fprintf(out, "%s\t%s\tefforts: %v\n", model.ID, model.Name, modelEffortsHuman(model.Efforts)); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(out, "Harness effort choices: %v (model compatibility may vary)\n", modelEffortsHuman(response.Efforts))
	return err
}

func writeModelsFailureHuman(out io.Writer, response Response) error {
	failure := response.Failure
	if _, err := fmt.Fprintf(out, "failure: %s (stage: %s, next action: %s)\n", failure.Code, failure.Stage, failure.NextAction); err != nil {
		return err
	}
	if failure.ReasonCode != "" {
		if _, err := fmt.Fprintf(out, "reason: %s\n", failure.ReasonCode); err != nil {
			return err
		}
	}
	if failure.RecoveryCommand != "" {
		if _, err := fmt.Fprintf(out, "recovery: %s\n", failure.RecoveryCommand); err != nil {
			return err
		}
	}
	if inspected := failure.Inspection; inspected != nil {
		if _, err := fmt.Fprintf(out, "inspection: %s (deadline: %s)\n", inspected.Class, inspected.DeadlineState); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(out, "error: %s\n", response.Error)
	return err
}

func modelEffortsHuman(values []string) string {
	if values == nil {
		return "unknown"
	}
	if len(values) == 0 {
		return "none reported"
	}
	return strings.Join(values, ", ")
}

// JoinCloseFailure keeps the primary failure first so its stage owns the
// public classification. A close fault alone is classified by its own stage.
func JoinCloseFailure(primary error, closeStage string, closeErr error) error {
	return errors.Join(primary, admissionfailure.WithStage(closeStage, closeErr))
}
