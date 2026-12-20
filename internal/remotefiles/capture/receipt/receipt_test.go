package receipt

import (
	"encoding/json"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
)

func TestTransferDescriptorsUseLiteralPathJSONKey(t *testing.T) {
	for _, value := range []any{manifest.Entry{Path: "selected"}, CapturedFile{Path: "selected", Status: "absent"}} {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err = json.Unmarshal(data, &fields); err != nil {
			t.Fatal(err)
		}
		if string(fields["path"]) != `"selected"` {
			t.Fatalf("missing contractual path key: %s", data)
		}
		if _, bad := fields["name"]; bad {
			t.Fatalf("unexpected descriptor name key: %s", data)
		}
	}
}
