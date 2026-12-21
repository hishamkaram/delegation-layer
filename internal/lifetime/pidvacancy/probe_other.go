//go:build !darwin && !linux

package pidvacancy

import "github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"

func probe(int) (bool, error) { return false, scopeerr.ErrUnsupported }
