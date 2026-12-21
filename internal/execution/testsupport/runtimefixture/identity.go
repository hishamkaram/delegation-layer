package runtimefixture

import (
	launchplan "github.com/hishamkaram/delegation-layer/internal/execution/plan"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func Pending(meta *taskmeta.MetaRecord, plan *launchplan.Plan) {
	meta.RuntimePreflightSHA256 = taskdigest.ComputeSHA256([]byte("required-runtime-capability"))
	meta.ProviderVersion = ""
	meta.EnvironmentRecorded = true
	meta.Environment = []string{"DELEGATE_EXECUTION_HELPER=echo"}
	plan.Environment = append([]string{}, meta.Environment...)
	plan.RuntimePreflightSHA256 = meta.RuntimePreflightSHA256
}

func Observed(plan launchplan.Plan) launchplan.Plan {
	plan.RuntimePreflightSHA256 = ""
	plan.ProviderRuntime = launchstamp.ProviderRuntimeIdentity{
		Executable: plan.Executable,
		Version:    "fixture-observed-v2",
		SHA256:     plan.ExecutableSHA256,
	}
	return plan
}
