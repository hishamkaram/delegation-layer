package teamcommand

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	diagnostictext "github.com/hishamkaram/delegation-layer/internal/app/diagnostic"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	"github.com/hishamkaram/delegation-layer/internal/app/teamfailure"

	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/teams"
	"github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

// Response describes configuration and mutation evidence, never readiness.
// It is separate from task responses because management has no task lifecycle.
type Response struct {
	SchemaVersion  int                  `json:"schema_version"`
	Command        string               `json:"command"`
	Action         string               `json:"action"`
	DefaultAction  string               `json:"default_action,omitempty"`
	Status         string               `json:"status"`
	CatalogID      string               `json:"catalog_id,omitempty"`
	Team           *contract.Record     `json:"team,omitempty"`
	Teams          *[]ListRow           `json:"teams,omitempty"`
	NextCursor     string               `json:"next_cursor,omitempty"`
	Mutation       *Mutation            `json:"mutation,omitempty"`
	Default        *DefaultResponse     `json:"default,omitempty"`
	Diagnostics    []Diagnostic         `json:"diagnostics,omitempty"`
	Failure        *teamfailure.Failure `json:"failure,omitempty"`
	Error          string               `json:"error,omitempty"`
	ErrorTruncated bool                 `json:"error_truncated,omitempty"`
}

type ListRow struct {
	Reference   taskteam.TeamReference `json:"reference"`
	Revision    int64                  `json:"revision"`
	Name        string                 `json:"name"`
	Purpose     string                 `json:"purpose"`
	RoleCount   int                    `json:"role_count"`
	MemberCount int                    `json:"member_count"`
	Truncated   bool                   `json:"truncated,omitempty"`
}

type Mutation struct {
	Operation  string                  `json:"operation"`
	Reference  *taskteam.TeamReference `json:"reference,omitempty"`
	Revision   int64                   `json:"revision,omitempty"`
	Validation *Validation             `json:"validation,omitempty"`
}

type Validation struct {
	Definition           string `json:"definition"`
	ProviderCapabilities string `json:"provider_capabilities"`
	Readiness            string `json:"readiness"`
}

type DefaultResponse struct {
	State     string                  `json:"state"`
	Reference *taskteam.TeamReference `json:"reference,omitempty"`
	Team      *contract.Record        `json:"team,omitempty"`
}

type Diagnostic struct {
	Code      string                  `json:"code"`
	Message   string                  `json:"message"`
	Reference *taskteam.TeamReference `json:"reference,omitempty"`
}

func teamsListCursor(ref taskteam.TeamReference) string { return ref.Scope + ":" + ref.TeamID }

func teamsListRow(record contract.Record) ListRow {
	name, nameTruncated := diagnostictext.Truncate(record.Definition.Name, 256)
	purpose, purposeTruncated := diagnostictext.Truncate(record.Definition.Purpose, 1024)
	return ListRow{
		Reference: record.Reference.Clone(), Revision: record.Revision,
		Name: name, Purpose: purpose, RoleCount: len(record.Definition.Roles), MemberCount: len(record.Definition.Members),
		Truncated: nameTruncated || purposeTruncated,
	}
}

func teamsDiagnostics(diagnostics []teams.Diagnostic) []Diagnostic {
	const maxDiagnostics = 100
	result := make([]Diagnostic, 0, min(len(diagnostics), maxDiagnostics)+1)
	for _, diagnostic := range diagnostics[:min(len(diagnostics), maxDiagnostics)] {
		message, _ := diagnostictext.Truncate(diagnostic.Message, 1024)
		result = append(result, Diagnostic{Code: diagnostic.Code, Message: message, Reference: diagnostic.Reference})
	}
	if len(diagnostics) > maxDiagnostics {
		result = append(result, Diagnostic{Code: "diagnostics_truncated", Message: fmt.Sprintf("%d additional invalid-record diagnostics omitted.", len(diagnostics)-maxDiagnostics)})
	}
	return result
}

func writeTeamsResponse(output io.Writer, response Response, asJSON bool) error {
	var buffer bytes.Buffer
	if asJSON {
		encoder := json.NewEncoder(&buffer)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(response); err != nil {
			return err
		}
	} else {
		writeHumanTeams(&buffer, response)
	}
	// A complete definition can occupy the whole control-record bound. Preserve
	// it and its typed envelope within the same extended bound as schedule show.
	if buffer.Len() > 2<<20 {
		return commandoutput.ErrJSONResponseTooLarge
	}
	return commandoutput.WriteAll(output, buffer.Bytes())
}

func writeHumanTeams(output *bytes.Buffer, response Response) {
	fmt.Fprintf(output, "teams action=%s status=%s", response.Action, response.Status)
	if response.DefaultAction != "" {
		fmt.Fprintf(output, " default_action=%s", response.DefaultAction)
	}
	output.WriteByte('\n')
	if response.Team != nil {
		writeHumanTeam(output, *response.Team)
	}
	if response.Teams != nil {
		for _, row := range *response.Teams {
			fmt.Fprintf(output, "team scope=%s id=%s revision=%d name=%q roles=%d members=%d\n", row.Reference.Scope, row.Reference.TeamID, row.Revision, row.Name, row.RoleCount, row.MemberCount)
		}
	}
	if response.Mutation != nil {
		fmt.Fprintf(output, "mutation=%s revision=%d\n", response.Mutation.Operation, response.Mutation.Revision)
		if response.Mutation.Validation != nil {
			output.WriteString("definition and static provider capabilities validated; provider readiness not checked\n")
		}
	}
	if response.Default != nil {
		fmt.Fprintf(output, "default=%s\n", response.Default.State)
		if response.Default.Team != nil {
			writeHumanTeam(output, *response.Default.Team)
		}
	}
	if response.NextCursor != "" {
		fmt.Fprintf(output, "next_cursor=%s\n", response.NextCursor)
	}
	for _, diagnostic := range response.Diagnostics {
		fmt.Fprintf(output, "diagnostic code=%s message=%q\n", diagnostic.Code, diagnostic.Message)
	}
	if response.Failure != nil {
		fmt.Fprintf(output, "error code=%s next_action=%s message=%q\n", response.Failure.Code, response.Failure.NextAction, response.Error)
	}
}

func writeHumanTeam(output *bytes.Buffer, record contract.Record) {
	fmt.Fprintf(output, "team scope=%s id=%s revision=%d name=%q purpose=%q\n", record.Reference.Scope, record.Reference.TeamID, record.Revision, record.Definition.Name, record.Definition.Purpose)
	if record.Definition.MemberUnavailable != "" {
		fmt.Fprintf(output, "member_unavailable=%s\n", record.Definition.MemberUnavailable)
	}
	for _, role := range record.Definition.Roles {
		fmt.Fprintf(output, "role id=%s name=%q responsibility=%q\n", role.ID, role.Name, role.Responsibility)
	}
	for _, member := range record.Definition.Members {
		fmt.Fprintf(output, "member id=%s name=%q roles=%s", member.ID, member.Name, strings.Join(member.RoleIDs, ","))
		if defaults := member.ExecutionDefaults; defaults != nil {
			fmt.Fprintf(output, " provider=%q model=%q effort=%q", defaults.Provider, defaults.Model, defaults.Effort)
		}
		output.WriteByte('\n')
	}
}
