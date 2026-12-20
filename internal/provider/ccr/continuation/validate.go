package continuation

import (
	"fmt"

	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Validate(predecessor taskspec.TaskRecord, predecessorMeta taskmeta.MetaRecord, successor taskspec.TaskRecord) error {
	contract, err := ccrcontract.PreparationForReference(predecessorMeta.Predicate, predecessor.Mode)
	if err != nil {
		return err
	}
	if contract.Launch == ccrcontract.ResumeRoutePreparation && predecessor.RequestedConfig.Model != successor.RequestedConfig.Model {
		return fmt.Errorf("%w: ccr exact-session continuation cannot change --model", providerpermission.ErrUnsupportedOption)
	}
	return nil
}
