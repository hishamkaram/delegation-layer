package teamcommand

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	teamargs "github.com/hishamkaram/delegation-layer/internal/app/commandparser/teams"
	"github.com/hishamkaram/delegation-layer/internal/app/teamcatalog"
	"github.com/hishamkaram/delegation-layer/internal/app/teamdefinition"
	"github.com/hishamkaram/delegation-layer/internal/app/teamproject"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"

	diagnostictext "github.com/hishamkaram/delegation-layer/internal/app/diagnostic"

	"github.com/hishamkaram/delegation-layer/internal/app/teamfailure"

	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/teams"
	"github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

const OperationTimeout = 10 * time.Second

func Run(a commandinput.Values, source teamcatalog.Source, input io.Reader, stdout, stderr io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), OperationTimeout)
	defer cancel()
	response, resultErr := Execute(ctx, a, source, input)
	exit := teamfailure.ExitCode(resultErr)
	if resultErr != nil {
		response.Status = "failed"
		response.Error, response.ErrorTruncated = diagnostictext.Truncate(resultErr.Error(), 4096)
		response.Failure = teamfailure.Describe(resultErr)
	}
	output := stdout
	if resultErr != nil && !a.JSON {
		output = stderr
	}
	if err := writeTeamsResponse(output, response, a.JSON); err != nil {
		if response.Mutation != nil && resultErr == nil {
			if reportErr := reportTeamsMutationOutputFailure(stderr, response, err); reportErr != nil {
				return 1
			}
		} else if _, reportErr := fmt.Fprintf(stderr, "writing Team response: %v\n", err); reportErr != nil {
			return 1
		}
		return 1
	}
	return exit
}

func reportTeamsMutationOutputFailure(stderr io.Writer, response Response, outputErr error) error {
	mutation := response.Mutation
	scope, id := "", ""
	if mutation.Reference != nil {
		scope, id = mutation.Reference.Scope, mutation.Reference.TeamID
	}
	_, err := fmt.Fprintf(stderr, "Team mutation succeeded: operation=%s scope=%s team=%s revision=%d catalog_id=%s. Output failed: %v. Inspect with teams show or teams default show using the same scope, Team ID and project context; do not repeat the mutation.\n", mutation.Operation, scope, id, mutation.Revision, response.CatalogID, outputErr)
	return err
}

func Execute(ctx context.Context, a commandinput.Values, source teamcatalog.Source, input io.Reader) (Response, error) {
	response := Response{SchemaVersion: commandoutput.SchemaVersion, Command: "teams", Action: a.TeamAction, DefaultAction: a.TeamDefaultAction, Status: "ok"}
	if err := teamargs.Validate(a); err != nil {
		return response, teamfailure.InvalidInput(err)
	}
	if a.TeamAction == "register" || a.TeamAction == "update" {
		return saveTeamsCommand(ctx, a, source, input, response)
	}
	catalog, err := source.Open()
	if err != nil {
		return response, err
	}
	if a.TeamAction == "list" {
		return listTeamsCommand(ctx, a, source, catalog, response)
	}
	if a.TeamAction == "default" {
		return defaultTeamsCommand(ctx, a, source, catalog, response)
	}
	ref, err := teamsCommandReference(ctx, a.TeamScope, a.TeamID, a, source)
	if err != nil {
		return response, err
	}
	switch a.TeamAction {
	case "show":
		record, id, lookupErr := catalog.Lookup(ctx, ref)
		if lookupErr != nil {
			return response, lookupErr
		}
		response.CatalogID, response.Team = id, &record
	case "delete":
		revision, deleteErr := catalog.Delete(ctx, ref, a.TeamExpectedRevision)
		if deleteErr != nil {
			return response, deleteErr
		}
		response.Mutation = &Mutation{Operation: "delete", Reference: &ref, Revision: revision}
	default:
		return response, fmt.Errorf("%w: unknown teams action", taskteam.ErrInvalidTeamSelection)
	}
	return response, nil
}

func saveTeamsCommand(ctx context.Context, a commandinput.Values, source teamcatalog.Source, input io.Reader, response Response) (Response, error) {
	definition, err := teamdefinition.Read(a.TeamDefinition, input)
	if err != nil {
		return response, err
	}
	id := a.TeamID
	if a.TeamAction == "register" {
		id = definition.ID
	}
	if definition.ID != id {
		return response, fmt.Errorf("%w: definition ID must match --team", contract.ErrInvalidDefinition)
	}
	ref, err := teamsCommandReference(ctx, a.TeamScope, id, a, source)
	if err != nil {
		return response, err
	}
	catalog, err := source.Open()
	if err != nil {
		return response, err
	}
	var record contract.Record
	var catalogID string
	if a.TeamAction == "register" {
		record, catalogID, err = catalog.Register(ctx, ref, definition)
	} else {
		record, catalogID, err = catalog.Update(ctx, ref, a.TeamExpectedRevision, definition)
	}
	if err != nil {
		return response, err
	}
	response.CatalogID = catalogID
	response.Mutation = &Mutation{
		Operation: a.TeamAction, Reference: &ref, Revision: record.Revision,
		Validation: &Validation{Definition: "validated", ProviderCapabilities: "validated", Readiness: "not_checked"},
	}
	return response, nil
}

func teamsCommandReference(ctx context.Context, scope, id string, a commandinput.Values, source teamcatalog.Source) (taskteam.TeamReference, error) {
	ref := taskteam.TeamReference{Scope: scope, TeamID: id}
	if scope == "project" {
		project, err := teamproject.Resolve(ctx, a.Cwd, a.ProjectRoot, source.Environment)
		if err != nil {
			return ref, err
		}
		ref.Project = &project
	}
	return ref, taskteam.ValidateTeamReference(ref)
}

func listTeamsCommand(ctx context.Context, a commandinput.Values, source teamcatalog.Source, catalog *teams.Catalog, response Response) (Response, error) {
	var project *taskteam.TeamProject
	if a.Cwd != "" {
		resolved, err := teamproject.Resolve(ctx, a.Cwd, a.ProjectRoot, source.Environment)
		if err != nil {
			message, _ := diagnostictext.Truncate(err.Error(), 768)
			response.Diagnostics = append(response.Diagnostics, Diagnostic{Code: "project_context", Message: "Only user Teams are listed; project context failed: " + message})
		} else {
			project = &resolved
		}
	}
	listing, err := catalog.List(ctx, project)
	if err != nil {
		return response, err
	}
	response.CatalogID = listing.CatalogID
	response.Diagnostics = append(response.Diagnostics, teamsDiagnostics(listing.Diagnostics)...)
	slices.SortFunc(listing.Records, func(left, right contract.Record) int {
		return strings.Compare(teamsListCursor(left.Reference), teamsListCursor(right.Reference))
	})
	rows := make([]ListRow, 0, a.TeamLimit)
	for _, record := range listing.Records {
		if teamsListCursor(record.Reference) <= a.TeamAfter {
			continue
		}
		if len(rows) == a.TeamLimit {
			response.NextCursor = teamsListCursor(rows[len(rows)-1].Reference)
			break
		}
		rows = append(rows, teamsListRow(record))
	}
	response.Teams = &rows
	if len(rows) == 0 {
		response.Status = "empty"
	}
	if len(response.Diagnostics) > 0 {
		response.Status = "partial"
	}
	return response, nil
}

func defaultTeamsCommand(ctx context.Context, a commandinput.Values, source teamcatalog.Source, catalog *teams.Catalog, response Response) (Response, error) {
	project, err := teamproject.Resolve(ctx, a.Cwd, a.ProjectRoot, source.Environment)
	if err != nil {
		return response, err
	}
	switch a.TeamDefaultAction {
	case "show":
		result, readErr := catalog.Default(ctx, project)
		if readErr != nil {
			return response, readErr
		}
		response.Default = &DefaultResponse{State: result.Status, Reference: result.Reference, Team: result.Record}
		if result.Status == "stale" {
			response.Status = "partial"
			response.Diagnostics = []Diagnostic{{Code: "stale_default", Message: "The project default references a deleted Team; explicitly set or clear it.", Reference: result.Reference}}
		}
	case "set":
		ref := taskteam.TeamReference{Scope: a.TeamScope, TeamID: a.TeamID}
		if ref.Scope == "project" {
			ref.Project = &project
		}
		if err = catalog.SetDefault(ctx, project, ref); err != nil {
			return response, err
		}
		response.Default = &DefaultResponse{State: "set", Reference: &ref}
		response.Mutation = &Mutation{Operation: "default_set", Reference: &ref}
	case "clear":
		if err = catalog.ClearDefault(ctx, project); err != nil {
			return response, err
		}
		response.Default = &DefaultResponse{State: "unset"}
		response.Mutation = &Mutation{Operation: "default_clear"}
	default:
		return response, fmt.Errorf("%w: unknown teams default action", taskteam.ErrInvalidTeamSelection)
	}
	return response, nil
}
