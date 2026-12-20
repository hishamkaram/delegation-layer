//go:build !linux && !darwin

package stagecommit

import (
	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
)

func NoReplace(int, string, string) error { return servicedef.ErrConfiguration }
