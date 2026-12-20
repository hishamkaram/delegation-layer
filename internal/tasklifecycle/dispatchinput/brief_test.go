package dispatchinput

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/briefinput"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
)

func TestEmptyBriefHasSharedInputIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.md")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := briefinput.ReadBrief(path); len(data) != 0 || !errors.Is(err, config.ErrBriefEmpty) {
		t.Fatalf("empty file bytes=%q err=%v; want empty-brief identity", data, err)
	}
	request := dispatchrequest.DispatchRequest{Config: taskrequest.TaskConfig{Budget: "1m"}, Root: filepath.Join(t.TempDir(), "state"), Cwd: t.TempDir(), BriefBytes: []byte{}}
	if _, _, _, err := Load(request); !errors.Is(err, config.ErrBriefEmpty) {
		t.Fatalf("empty supplied brief err=%v; want empty-brief identity", err)
	}
}
