package protocol

import (
	"errors"
)

var (
	ErrOwnerPending      = errors.New("infrastructure owner preparation pending")
	ErrOwnerBusy         = errors.New("infrastructure owner preparation busy")
	ErrOwnerIncompatible = errors.New("infrastructure owner request incompatible")
	ErrOwnerRequest      = errors.New("infrastructure owner request failed")
)
