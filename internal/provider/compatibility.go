// Package provider contains the consumer-owned provider contract and catalog.
// Concrete adapters live in child packages and are registered by composition
// roots; this package never imports an adapter implementation.
package provider

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

// ErrProfileUnavailable identifies a provider mode or runtime that cannot
// be prepared for this request.
var ErrProfileUnavailable = contract.ErrProfileUnavailable

// These compatibility names preserve the original catalog spelling and type identity.
// New consumers import provider/contract directly.
const (
	OptionInteractive   = contract.OptionInteractive
	OptionContinuation  = contract.OptionContinuation
	OptionEffort        = contract.OptionEffort
	OptionModel         = contract.OptionModel
	OptionNativeTimeout = contract.OptionNativeTimeout
	OptionReviewTarget  = contract.OptionReviewTarget
)

type (
	ContinuationMode    = contract.ContinuationMode
	ReadOnlyMechanism   = contract.ReadOnlyMechanism
	ReadOnlyContainment = contract.ReadOnlyContainment
	ReadOnlyCapability  = contract.ReadOnlyCapability
	RuntimeCapability   = contract.RuntimeCapability
	Description         = contract.Description
)

const (
	ContinuationNative      = contract.ContinuationNative
	ContinuationCheckpoint  = contract.ContinuationCheckpoint
	ContinuationUnsupported = contract.ContinuationUnsupported

	ReadOnlyNativePlan    = contract.ReadOnlyNativePlan
	ReadOnlyNativeSandbox = contract.ReadOnlyNativeSandbox
	ReadOnlyToolAllowlist = contract.ReadOnlyToolAllowlist

	ReadOnlyProviderOwned = contract.ReadOnlyProviderOwned
)
