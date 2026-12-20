package repairconfig

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configfixture"
	protocolconfig "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/config"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func TestPrivateEditConfigPublishesFilesModeCreateOnce(t *testing.T) {
	dir := testsupport.PinnedTemp(t, nil)
	base := dir.Path()
	sourcePath := filepath.Join(base, "pueue.yml")
	source := []byte(configfixture.ConfigYAML(base))
	if err := dir.Write("pueue.yml", source); err != nil {
		t.Fatal(err)
	}
	digest := taskdigest.ComputeSHA256(source)
	path, err := Legacy(base, sourcePath, digest)
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(base, "pueue-edit.yml") {
		t.Fatalf("edit config path = %q", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := protocolconfig.ParseConfig(data)
	if err != nil || parsed.Client.EditMode != "files" {
		t.Fatalf("edit config did not select file mode: %s", data)
	}
	if _, err = Legacy(base, sourcePath, digest); err != nil {
		t.Fatalf("identical create-once edit config was rejected: %v", err)
	}
	conflict, err := dir.OpenFile(filepath.Base(path), os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := conflict.WriteString("client: {}\n")
	if err = errors.Join(writeErr, conflict.Close()); err != nil {
		t.Fatal(err)
	}
	if _, err = Legacy(base, sourcePath, digest); err == nil {
		t.Fatal("conflicting edit config was overwritten")
	}
}

func TestPrivateEditConfigPreservesBoundPrivateSettings(t *testing.T) {
	dir := testsupport.PinnedTemp(t, nil)
	base := dir.Path()
	sourcePath := filepath.Join(base, "pueue.yml")
	source := strings.Replace(configfixture.ConfigYAML(base), "  unix_socket_path: "+strconv.Quote(filepath.Join(base, "run", "pueue.sock")), "  unix_socket_path: "+strconv.Quote(filepath.Join(base, "custom.sock")), 1)
	source = strings.Replace(source, "client:\n", "client:\n  edit_mode: toml\n", 1)
	if err := dir.Write("pueue.yml", []byte(source)); err != nil {
		t.Fatal(err)
	}
	before, err := protocolconfig.ParseConfig([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	digest := taskdigest.ComputeSHA256([]byte(source))
	path, err := Legacy(base, sourcePath, digest)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	after, err := protocolconfig.ParseConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	if after.Client.EditMode != "files" || !reflect.DeepEqual(after.Shared, before.Shared) || !reflect.DeepEqual(after.Daemon, before.Daemon) {
		t.Fatalf("edit config changed bound settings: before=%+v after=%+v", before, after)
	}
	if _, err = Legacy(base, sourcePath, strings.Repeat("0", 64)); err == nil {
		t.Fatal("changed supervisor config digest was accepted")
	}
}
