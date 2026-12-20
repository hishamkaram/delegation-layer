package projection

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	projected "github.com/hishamkaram/delegation-layer/internal/inspection/contract/projection"

	"github.com/hishamkaram/delegation-layer/internal/inspection/probe/internal/budget"
	"github.com/hishamkaram/delegation-layer/internal/inspection/probe/internal/fetch"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
)

// Run invokes one validated pure projector. A native-only
// definition invokes Project once. A remote definition invokes Authorization
// once and performs at most one HTTPS GET when required is true. The caller's
// native slice is never mutated or cleared.
func Run(ctx context.Context, definition providerinspection.InspectionDefinition, native []byte) (json.RawMessage, error) {
	return runProjectionWithTransport(ctx, definition, native, nil)
}

// runProjectionWithTransport is the deterministic transport seam used by
// package tests. A nil transport selects the production transport, which has
// no proxy and leaves TLS verification to the standard library defaults.
func runProjectionWithTransport(ctx context.Context, definition providerinspection.InspectionDefinition, native []byte, transport http.RoundTripper) (json.RawMessage, error) {
	if err := budget.Require(ctx); err != nil {
		return nil, err
	}
	snapshot, _, snapshotErr := definition.Snapshot()
	if snapshotErr != nil {
		return nil, projected.ErrProjectionDefinition
	}
	if int64(len(native)) > snapshot.OutputLimit {
		return nil, projected.ErrProjectionNativeTooLarge
	}
	ownedNative := append([]byte(nil), native...)
	defer clear(ownedNative)

	if snapshot.Remote == nil {
		if ctxErr := budget.Err(ctx); ctxErr != nil {
			return nil, ctxErr
		}
		facts, callbackErr := invokeNativeProject(snapshot.Project, ownedNative)
		if callbackErr != nil {
			return nil, callbackErr
		}
		if ctxErr := budget.Err(ctx); ctxErr != nil {
			return nil, ctxErr
		}
		return projected.CanonicalProjectionFacts(facts)
	}

	return runRemoteProjection(ctx, snapshot.Remote, ownedNative, transport)
}

func runRemoteProjection(ctx context.Context, definition *providerinspection.HTTPInspectionDefinition, native []byte, transport http.RoundTripper) (facts json.RawMessage, resultErr error) {
	if definition == nil || definition.Authorization == nil || definition.Project == nil {
		return nil, projected.ErrProjectionDefinition
	}

	defer func() {
		if recovered := recover(); recovered != nil {
			facts = nil
			resultErr = projected.ErrProjectionHTTP
		}
	}()
	if ctxErr := budget.Err(ctx); ctxErr != nil {
		return nil, ctxErr
	}

	authorization, required, callbackErr := invokeAuthorization(definition.Authorization, native)
	if callbackErr != nil {
		return nil, callbackErr
	}
	if ctxErr := budget.Err(ctx); ctxErr != nil {
		return nil, ctxErr
	}
	if !required {
		return projectWithoutRemoteFetch(ctx, definition.Project, authorization, native)
	}
	if err := validateAuthorizationValue(authorization); err != nil {
		return nil, err
	}
	body, status, fetchErr := fetch.Get(ctx, definition, authorization, transport)
	if fetchErr != nil {
		return nil, fetchErr
	}
	defer clear(body)
	facts, callbackErr = invokeRemoteProject(definition.Project, native, status, body)
	if callbackErr != nil {
		return nil, callbackErr
	}
	if ctxErr := budget.Err(ctx); ctxErr != nil {
		return nil, ctxErr
	}
	canonical, factsErr := projected.CanonicalProjectionFacts(facts)
	return canonical, factsErr
}

func projectWithoutRemoteFetch(ctx context.Context, project func([]byte, int, []byte) (json.RawMessage, error), authorization string, native []byte) (json.RawMessage, error) {
	if authorization != "" {
		return nil, projected.ErrProjectionCallback
	}
	facts, callbackErr := invokeRemoteProject(project, native, 0, nil)
	if callbackErr != nil {
		return nil, callbackErr
	}
	if ctxErr := budget.Err(ctx); ctxErr != nil {
		return nil, ctxErr
	}
	return projected.CanonicalProjectionFacts(facts)
}

func validateAuthorizationValue(value string) error {
	if value == "" || strings.TrimSpace(value) == "" || !utf8.ValidString(value) || strings.ContainsAny(value, "\r\n") || strings.ContainsRune(value, '\x00') {
		return projected.ErrProjectionCallback
	}
	return nil
}

func invokeNativeProject(project func([]byte) (json.RawMessage, error), native []byte) (facts json.RawMessage, resultErr error) {
	if project == nil {
		return nil, projected.ErrProjectionDefinition
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			facts = nil
			resultErr = projected.ErrProjectionCallback
		}
	}()
	facts, callbackErr := project(native)
	if callbackErr != nil {
		return nil, projected.ErrProjectionCallback
	}
	return facts, nil
}

func invokeAuthorization(authorize func([]byte) (string, bool, error), native []byte) (value string, required bool, resultErr error) {
	if authorize == nil {
		return "", false, projected.ErrProjectionDefinition
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			value = ""
			required = false
			resultErr = projected.ErrProjectionCallback
		}
	}()
	value, required, callbackErr := authorize(native)
	if callbackErr != nil {
		return "", false, projected.ErrProjectionCallback
	}
	return value, required, nil
}

func invokeRemoteProject(project func([]byte, int, []byte) (json.RawMessage, error), native []byte, status int, body []byte) (facts json.RawMessage, resultErr error) {
	if project == nil {
		return nil, projected.ErrProjectionDefinition
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			facts = nil
			resultErr = projected.ErrProjectionCallback
		}
	}()
	facts, callbackErr := project(native, status, body)
	if callbackErr != nil {
		return nil, projected.ErrProjectionCallback
	}
	return facts, nil
}
