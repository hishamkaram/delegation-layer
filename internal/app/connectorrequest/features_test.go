package connectorrequest_test

import (
	"bytes"
	"reflect"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/readresponse"

	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
)

func TestNativeFeatureProjectionRequiresExplicitOptIn(t *testing.T) {
	f := connectorfixture.Open(t)
	legacy, modern := readContextForTest(t, f, false), readContextForTest(t, f, true)
	expected := []string{"task-observe-v1", "task-read-v1", "task-history-v1", "task-events-v1", "task-log-range-v1", "native-catalog-read-v1", "device-filesystem-v1", "gateway-permission-default-v2", "byte-path-context-v1"}
	for _, feature := range expected {
		if slices.Contains(legacy.Connector.Features, feature) {
			t.Fatalf("flagless context advertised new compiled feature %s", feature)
		}
		if !slices.Contains(modern.Connector.Features, feature) {
			t.Fatalf("opt-in context omitted %s", feature)
		}
	}
	modern.Connector.Features = slices.DeleteFunc(modern.Connector.Features, func(value string) bool { return slices.Contains(expected, value) })
	if !reflect.DeepEqual(legacy, modern) {
		t.Fatal("feature opt-in changed unrelated context fields")
	}
}

func readContextForTest(t *testing.T, f *connectorfixture.State, optIn bool) controlresponse.Envelope {
	t.Helper()
	args := []string{"context", "inspect", "--root", f.Store.Root, "--json"}
	if optIn {
		args = append(args, "--include-native-features")
	}
	var stdout, stderr bytes.Buffer
	if code := app.Run(args, &stdout, &stderr, connectorDependencies()); code != 0 {
		t.Fatalf("context exit=%d stderr=%s stdout=%s", code, stderr.Bytes(), stdout.Bytes())
	}
	var response controlresponse.Envelope
	if err := readresponse.Decode(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response
}

func TestNativeFeatureProjectionKeepsPersistedDeviceReadinessSeparate(t *testing.T) {
	f := connectorfixture.Open(t)
	before := readContextForTest(t, f, true)
	if slices.Contains(before.Connector.Features, rootfeature.DevicePathContextFeature) {
		t.Fatal("compiled feature projection fabricated persisted device path readiness")
	}
	if err := f.Store.EnableWorkspaceConnectorContext(t.Context(), true, false, true); err != nil {
		t.Fatal(err)
	}
	after := readContextForTest(t, f, true)
	if !slices.Contains(after.Connector.Features, rootfeature.DevicePathContextFeature) {
		t.Fatal("explicit persisted device path activation was not advertised")
	}
	if before.Connector.RootToken != after.Connector.RootToken {
		t.Fatal("feature activation changed selected root identity")
	}
}
