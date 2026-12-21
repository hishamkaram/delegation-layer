package access

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/selectedprofile"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/sdkfixture"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/rootcontext"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
)

type accessCommandClient struct {
	sdkfixture.Client
	policy               deviceclient.AccessPolicy
	readErr, errorUpdate error
	updateRevision       uint64
	updateCalls          int
	migration            deviceclient.ProfileMigrationOptions
}

func (c *accessCommandClient) GetAccessPolicy(context.Context, string) (deviceclient.AccessPolicy, error) {
	return c.policy, c.readErr
}

func (c *accessCommandClient) UpdateAccessPolicy(_ context.Context, _ string, revision uint64, mode deviceclient.AccessMode) (deviceclient.AccessPolicy, error) {
	c.updateCalls++
	c.updateRevision = revision
	if c.errorUpdate != nil {
		return deviceclient.AccessPolicy{}, c.errorUpdate
	}
	c.policy = deviceclient.AccessPolicy{Mode: mode, Revision: revision + 1}
	return c.policy, nil
}

func (c *accessCommandClient) MigrateProfile(_ context.Context, options deviceclient.ProfileMigrationOptions) (deviceclient.ProfileMigrationPreview, error) {
	c.migration = options
	c.policy = deviceclient.AccessPolicy{Mode: deviceclient.AccessWorkspaces, Revision: 1}
	if options.AdoptUnrestricted {
		c.policy = deviceclient.AccessPolicy{Mode: deviceclient.AccessUnrestricted, Revision: 2}
	}
	return deviceclient.ProfileMigrationPreview{}, nil
}

func TestAccessSetUsesSDKRevisionWithoutChangingNativeRoot(t *testing.T) {
	root, observed, err := rootcontext.Inspect(t.Context(), filepath.Join(t.TempDir(), "state"), predicate.Default(), true)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	client := &accessCommandClient{policy: deviceclient.AccessPolicy{Mode: deviceclient.AccessUnrestricted, Revision: 7}}
	client.Local = deviceclient.LocalContextInfo{DelegateRoot: root, DelegateRootContext: observed.RootToken}
	args := input.Arguments{Action: "access", AccessAction: "set", AccessMode: "workspaces"}
	profile := selectedprofile.Profile{Directory: filepath.Join(root, "gateway"), Client: client, Predicates: predicate.Default()}
	response, err := Run(t.Context(), profile, args, gatewayreply.Response{})
	if err != nil || client.updateCalls != 1 || client.updateRevision != 7 || response.Access == nil || response.Access.Revision != 8 || response.Access.Mode != deviceclient.AccessWorkspaces {
		t.Fatalf("lost SDK CAS/selection: response=%+v err=%v", response, err)
	}
	after, err := os.ReadFile(filepath.Join(root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("access policy edit activated Native root")
	}
	client.errorUpdate = deviceclient.ErrConflict
	_, err = Run(t.Context(), profile, args, gatewayreply.Response{})
	if !errors.Is(err, deviceclient.ErrConflict) || client.updateCalls != 2 {
		t.Fatal("conflict retried or hidden", err)
	}
}

func TestAccessMigrationAdoptionIsExplicitAndActivationSeparate(t *testing.T) {
	for _, adopt := range []bool{false, true} {
		t.Run(map[bool]string{false: "preserve", true: "adopt"}[adopt], func(t *testing.T) {
			root, observed, err := rootcontext.Inspect(t.Context(), filepath.Join(t.TempDir(), "state"), predicate.Default(), true)
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(filepath.Join(root, "root.json"))
			if err != nil {
				t.Fatal(err)
			}
			client := &accessCommandClient{}
			client.Local = deviceclient.LocalContextInfo{DelegateRoot: root, DelegateRootContext: observed.RootToken}
			args := input.Arguments{Action: "access", AccessAction: "migrate", AdoptUnrestricted: adopt, AcceptExecutionPolicyRemoval: true}
			profile := selectedprofile.Profile{Directory: filepath.Join(root, "gateway"), Client: client, Predicates: predicate.Default()}
			response, err := Run(t.Context(), profile, args, gatewayreply.Response{})
			if err != nil || client.migration.AdoptUnrestricted != adopt || !client.migration.AcceptExecutionPolicyRemoval {
				t.Fatal("migration acceptance/adoption lost", err)
			}
			assertAccessMigrationResult(t, adopt, response)
			after, err := os.ReadFile(filepath.Join(root, "root.json"))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Fatal("profile migration activated Native feature")
			}
		})
	}
}

func assertAccessMigrationResult(t *testing.T, adopt bool, response gatewayreply.Response) {
	t.Helper()
	want := deviceclient.AccessWorkspaces
	if adopt {
		want = deviceclient.AccessUnrestricted
	}
	if response.Access == nil || response.Access.Mode != want {
		t.Fatal("wrong migrated access", response.Access)
	}
	if adopt && (response.ExecutionReadiness != "device_path_activation_required" || response.NextAction != "run_explicit_device_path_root_cutover") {
		t.Fatal("missing separate Native prerequisite", response)
	}
}

func TestConnectAccessUsesSDKProfileAbsenceAndPreservesReconnect(t *testing.T) {
	_, absent := deviceclient.GetAccessPolicy(t.Context(), filepath.Join(t.TempDir(), "missing-profile"))
	if !deviceclient.IsProfileAbsent(absent) {
		t.Fatalf("SDK did not establish genuine profile absence: %v", absent)
	}
	for _, tc := range []struct {
		name, explicit string
		policy         deviceclient.AccessPolicy
		cause          error
		want           deviceclient.AccessMode
		wantErr        error
	}{
		{name: "new default", cause: absent, want: deviceclient.AccessUnrestricted},
		{name: "new explicit restricted", explicit: "workspaces", cause: absent, want: deviceclient.AccessWorkspaces},
		{name: "reconnect preserves", policy: deviceclient.AccessPolicy{Mode: deviceclient.AccessWorkspaces, Revision: 4}, want: deviceclient.AccessWorkspaces},
		{name: "conflicting reconnect", explicit: "unrestricted", policy: deviceclient.AccessPolicy{Mode: deviceclient.AccessWorkspaces, Revision: 4}, wantErr: deviceclient.ErrConflict},
		{name: "joined fault is not new", cause: errors.Join(absent, os.ErrPermission), wantErr: os.ErrPermission},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &accessCommandClient{policy: tc.policy, readErr: tc.cause}
			profile := selectedprofile.Profile{Client: client}
			mode, err := ConnectMode(t.Context(), profile, input.Arguments{AccessMode: tc.explicit})
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatal("incorrect error", err)
				}
				return
			}
			if err != nil || mode != tc.want {
				t.Fatalf("mode=%s err=%v", mode, err)
			}
		})
	}
}

func TestDeviceRootSetupIsCreateOnlyAndExistingRootNeedsCutover(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	_, first, err := rootcontext.Inspect(t.Context(), root, predicate.Default(), true)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = rootcontext.Inspect(t.Context(), root, predicate.Default(), true, true)
	if !errors.Is(err, rootcontext.ErrDevicePathActivationRequired) {
		t.Fatal("existing root auto-upgraded", err)
	}
	after, err := os.ReadFile(filepath.Join(root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) || slices.Contains(first.Features, rootfeature.DevicePathContextFeature) {
		t.Fatal("existing root mutation")
	}
	_, created, err := rootcontext.Inspect(t.Context(), filepath.Join(t.TempDir(), "fresh"), predicate.Default(), true, true)
	if err != nil || !slices.Contains(created.Features, rootfeature.DevicePathContextFeature) {
		t.Fatal("new unrestricted setup missing feature", err)
	}
}
