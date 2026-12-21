package schedulerow

import (
	"database/sql"
	"fmt"

	schedulehookcontract "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/hook"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleinstant "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/instant"
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/internal/sqlitestore/internal/storedvalue"
)

const Columns = `schedule_id, created_at_unix_nanos, cron, timezone, request_json,
	brief_sha256, definition_sha256, state, cursor_unix_nanos,
 (SELECT hook_json FROM schedule_hooks WHERE schedule_hooks.schedule_id = schedules.schedule_id)`

type headerRow struct {
	id, cron, timezone, briefSHA256, definitionSHA256, state string
	created, cursor                                          int64
	request                                                  []byte
	hook                                                     []byte
}

type (
	Full struct {
		headerRow
		brief []byte
	}
	Summary struct {
		headerRow
		length int64
	}
)

func (r *Full) Scan(source *sql.Row) error { return source.Scan(append(r.targets(), &r.brief)...) }

// Both sql.Row and sql.Rows provide database/sql scan semantics.
func (r *Summary) Scan(source interface{ Scan(...any) error }) error {
	return source.Scan(append(r.targets(), &r.length)...)
}

// targets lists scan destinations in Columns order; database/sql's
// Scan API takes them as any.
func (r *headerRow) targets() []any {
	return []any{&r.id, &r.created, &r.cron, &r.timezone, &r.request, &r.briefSHA256, &r.definitionSHA256, &r.state, &r.cursor, &r.hook}
}

func (r *headerRow) header() (contract.DefinitionHeader, error) {
	request, err := schedulerequest.DecodeRequest(r.request)
	if err != nil {
		return contract.DefinitionHeader{}, storedvalue.Fault("schedule "+r.id+" request", err)
	}
	var hook *schedulehookcontract.FailureHook
	if len(r.hook) > 0 {
		if err := controlrecord.DecodeStrict(r.hook, &hook); err != nil {
			return contract.DefinitionHeader{}, storedvalue.Fault("hook", err)
		}
		if hook == nil {
			return contract.DefinitionHeader{}, storedvalue.Fault("hook", fmt.Errorf("null hook"))
		}
	}
	return contract.DefinitionHeader{
		Hook:       hook,
		ScheduleID: r.id,
		CreatedAt:  scheduleinstant.InstantFromUnixNanos(r.created),
		Cron:       r.cron,
		Timezone:   r.timezone,
		Request:    request,
	}, nil
}

func (r *Full) Decode() (contract.Schedule, error) {
	header, err := r.header()
	if err != nil {
		return contract.Schedule{}, err
	}
	definition := contract.Definition{DefinitionHeader: header, Brief: r.brief}
	stored := contract.Digests{BriefSHA256: r.briefSHA256, DefinitionSHA256: r.definitionSHA256}
	if err := contract.VerifyDefinitionDigests(definition, stored); err != nil {
		return contract.Schedule{}, storedvalue.Fault("schedule "+r.id, err)
	}
	schedule := contract.Schedule{Definition: definition, State: contract.State(r.state), Cursor: scheduleinstant.InstantFromUnixNanos(r.cursor)}
	if err := contract.ValidateSchedule(schedule); err != nil {
		return contract.Schedule{}, storedvalue.Fault("schedule "+r.id, err)
	}
	return schedule, nil
}

func (r *Summary) Decode() (contract.ScheduleSummary, error) {
	header, err := r.header()
	if err != nil {
		return contract.ScheduleSummary{}, err
	}
	summary := contract.ScheduleSummary{
		Header:      header,
		Digests:     contract.Digests{BriefSHA256: r.briefSHA256, DefinitionSHA256: r.definitionSHA256},
		BriefLength: r.length,
		State:       contract.State(r.state),
		Cursor:      scheduleinstant.InstantFromUnixNanos(r.cursor),
	}
	if err := contract.ValidateSummary(summary); err != nil {
		return contract.ScheduleSummary{}, storedvalue.Fault("schedule "+r.id+" summary", err)
	}
	return summary, nil
}
