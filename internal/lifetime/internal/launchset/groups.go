package launchset

import (
	"fmt"
	"sort"

	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func Group(refs []launchidentity.LaunchRef, validateSignalTarget func(int) error) (map[int][]launchidentity.LaunchRef, error) {
	groups := make(map[int][]launchidentity.LaunchRef)
	for _, ref := range refs {
		if err := launchidentity.Validate(ref); err != nil || ref.PGID() <= 1 {
			return nil, fmt.Errorf("%w: process-group launch reference is invalid", scopeerr.ErrInvalidLaunchRef)
		}
		if err := validateSignalTarget(ref.PGID()); err != nil {
			return nil, err
		}
		groups[ref.PGID()] = AppendUnique(groups[ref.PGID()], ref)
	}
	return groups, nil
}

func SortedGroupIDs(groups map[int][]launchidentity.LaunchRef) []int {
	ids := make([]int, 0, len(groups))
	for id := range groups {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	return ids
}
