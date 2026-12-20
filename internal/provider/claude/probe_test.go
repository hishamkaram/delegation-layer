package claude

import (
	"os"
	"reflect"
	"testing"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clprofilefixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/profilefixture"
	clrequestfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/requestfixture"
	clrevisionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/revisionfixture"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// baselineAdmissionCapability is the pending runtime capability digest that
// the baseline release (0b5a725) recorded when it admitted a print task under
// its then-current reference, now the frozen advisory revision. That release
// probed only the stable --print flag. The oracle is built from that literal
// flag set through the shared provider constructor, never through this
// package's reference-to-probe mapping.
func baselineAdmissionCapability(t *testing.T, request taskspec.TaskRecord, environment []string) string {
	t.Helper()
	cli, err := providercli.LocateCLI("claude", os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	definition, err := providerinspection.NewRuntimeInspectionDefinition(cli, request.CanonicalCwd, environment, providercontract.RuntimeCapability{RequiredFlags: []string{"--print"}})
	if err != nil {
		t.Fatal(err)
	}
	capability, err := providerinspection.RuntimeCapabilityDigest(definition)
	if err != nil {
		t.Fatal(err)
	}
	return capability
}

// TestFrozenAdvisoryPrintRecordsKeepTheirAdmittedProbe reconstructs a pending
// print task admitted by the baseline release under the reference that is now
// the frozen advisory revision. It must rebuild the exact runtime probe that
// admission recorded, in both modes, so an unchanged CLI still matches the
// recorded capability digest.
func TestFrozenAdvisoryPrintRecordsKeepTheirAdmittedProbe(t *testing.T) {
	directory := clprofilefixture.Environment(t)
	baselineDigests := map[string]string{clcontract.Mode: clrevisionfixture.AdvisoryReadDigest, clcontract.WorkspaceWriteMode: clrevisionfixture.AdvisoryWriteDigest}
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		request := clrequestfixture.Request()
		request.CanonicalCwd, request.Mode, request.RequestedConfig.Permission = directory, mode, mode
		reference := clcontract.AdvisoryReference(mode)
		if reference.SHA256 != baselineDigests[mode] {
			t.Fatalf("%s advisory reference %s is not the baseline admission reference", mode, reference.SHA256)
		}
		// The launch scope and native policy an admission records do not depend
		// on the reference; only the capability digest comes from the oracle.
		fresh, err := PrepareCandidate(request, os.Environ())
		if err != nil {
			t.Fatal(err)
		}
		admitted, err := fresh.Admit()
		if err != nil {
			t.Fatal(err)
		}
		meta := taskmeta.MetaRecord{
			Predicate: reference, EffectiveConfig: admitted.Effective, Environment: admitted.Plan.Environment, EnvironmentRecorded: true,
			RuntimePreflightSHA256: baselineAdmissionCapability(t, request, admitted.Plan.Environment),
		}
		existing, err := PrepareExistingCandidate(request, meta, os.Environ())
		if err != nil {
			t.Fatalf("%s reconstruction: %v", mode, err)
		}
		if flags := existing.Inspection.Runtime.RequiredFlags; !reflect.DeepEqual(flags, []string{"--print"}) {
			t.Errorf("%s %s reconstructed probe flags=%q, want the admitted --print", mode, reference.Version, flags)
		}
		capability, err := providerinspection.RuntimeCapabilityDigest(*existing.Inspection)
		if err != nil || capability != meta.RuntimePreflightSHA256 || !reflect.DeepEqual(existing.Inspection.Environment, meta.Environment) {
			t.Errorf("%s %s reconstructed capability=%s err=%v, want the admitted %s", mode, reference.Version, capability, err, meta.RuntimePreflightSHA256)
		}
	}
}
