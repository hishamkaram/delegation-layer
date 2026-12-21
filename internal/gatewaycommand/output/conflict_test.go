package output_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	gatewayoutput "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/output"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/sourceconflict"
)

func TestGatewayUpgradeConflictProjectionPreservesWholeError(t *testing.T) {
	conflict := sourceconflict.NewSourceConflict(sourceconflict.ConflictRetainedTarget, sourceconflict.ConflictSelectedExecutableChanged)
	other := sourceconflict.NewSourceConflict(sourceconflict.ConflictRetainedSource, sourceconflict.ConflictSavedSourceChanged)
	for _, test := range []struct {
		name   string
		err    error
		detail bool
	}{
		{"pure", conflict, true},
		{"matching join", errors.Join(conflict, conflict), true},
		{"different comparisons", errors.Join(conflict, other), false},
		{"record fault", errors.Join(conflict, guiupgrade.ErrRecord), false},
		{"context fault", errors.Join(conflict, context.Canceled), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var output, diagnostic bytes.Buffer
			response := gatewayreply.Response{Action: "upgrade", SourceConflict: &sourceconflict.SourceConflictDetail{Stage: sourceconflict.ConflictChildSource, Cause: sourceconflict.ConflictSavedSourceChanged}}
			if code := gatewayoutput.Present(response, test.err, true, &output, &diagnostic); code != 1 {
				t.Fatalf("wrong conflict exit: %d", code)
			}
			var decoded gatewayreply.Response
			if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
				t.Fatal(err)
			}
			wantFailure := "gateway_source_conflict"
			if test.name == "record fault" {
				wantFailure = "gateway_upgrade_record_invalid"
			}
			if decoded.Failure != wantFailure || (decoded.SourceConflict != nil) != test.detail {
				t.Fatalf("wrong whole-error projection: %s", output.String())
			}
			if test.detail && (decoded.SourceConflict.Stage != sourceconflict.ConflictRetainedTarget || decoded.SourceConflict.Cause != sourceconflict.ConflictSelectedExecutableChanged) {
				t.Fatalf("wrong detail: %+v", decoded.SourceConflict)
			}
		})
	}
}
