// Package admission holds admission fixtures.
package admission

import (
	"context"

	"example.test/fixture/internal/inspection"
	"example.test/fixture/internal/pueue"
	"example.test/fixture/internal/supervisor/scheduling/submission"
	"example.test/fixture/internal/taskdir"
	workspaceoperation "example.test/fixture/internal/workspace/operation"
)

// eager publishes the submission marker in production code.
func eager(td *taskdir.TaskDir) (*taskdir.SubmissionPermit, error) {
	return td.PrepareSubmission() // want "admission/eager-publish taskdir.TaskDir).PrepareSubmission referenced outside its owners: eager submission publication is fixture-only"
}

// publishEarly publishes the marker outside the final-consume callback.
func publishEarly(ctx context.Context, reservation *taskdir.SubmissionReservation) error {
	return reservation.PublishAndConsumeContext(ctx) // want "admission/marker-owner taskdir.SubmissionReservation).PublishAndConsumeContext referenced outside its owners: the submission marker is published only by the final-consume callback"
}

// genericClaim claims the dedicated submission guard generically.
func genericClaim(ctx context.Context, operation *workspaceoperation.Operation) (bool, error) {
	return operation.Claim(ctx, "submission.json") // want "admission/generic-claim generic claim of dedicated guard submission.json"
}

// ungated submits without the application gate.
func ungated(ctx context.Context, client *pueue.Client, reservation *taskdir.SubmissionReservation) error {
	return client.SubmitStagedWithGate(ctx, reservation, nil) // want "admission/nil-gate production submission without a gate: pueue.Client).SubmitStagedWithGate"
}

// nilGateVariable passes a gate variable that is never set.
func nilGateVariable(ctx context.Context, client *pueue.Client, reservation *taskdir.SubmissionReservation) error {
	var gate pueue.SubmissionGate
	return client.SubmitStagedWithGate(ctx, reservation, gate) // want "admission/nil-gate production submission without a gate: pueue.Client).SubmitStagedWithGate"
}

// submitBeforeProof mutates the queue from records it has not proven.
func submitBeforeProof(ctx context.Context, dir *taskdir.ControlDir, client *pueue.Client, reservation *taskdir.SubmissionReservation) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if _, err := tx.Put("owner.json", "owner"); err != nil { // want "ownership/journal taskdir.ControlTransaction).Put referenced outside its owners: control writes belong to the journal owner"
			return err
		}
		return client.SubmitStagedWithGate(ctx, reservation, submission.SubmissionGate("root")) // want "proof/before-effect pueue.Client).SubmitStagedWithGate acts outside the journal before a checked tx.Prove()"
	})
}

// eagerInspectionClaim claims the inspection submission guard eagerly.
func eagerInspectionClaim(operation *inspection.Operation) error {
	return operation.ClaimSubmission() // want "admission/marker-owner operation.Operation).ClaimSubmission referenced outside its owners: the eager inspection submission claim is fixture-only"
}

// unresolvedClaim claims a guard whose name it cannot show is not dedicated.
func unresolvedClaim(ctx context.Context, operation *workspaceoperation.Operation, name string) (bool, error) {
	return operation.Claim(ctx, name) // want "admission/generic-claim generic claim of an unresolved guard name name"
}

// ungatedMethodExpression submits without a gate through a method
// expression, whose receiver shifts the arguments.
func ungatedMethodExpression(ctx context.Context, client *pueue.Client, reservation *taskdir.SubmissionReservation) error {
	return (*pueue.Client).SubmitStagedWithGate(client, ctx, reservation, nil) // want "admission/nil-gate production submission without a gate: pueue.Client).SubmitStagedWithGate"
}

// ungatedMethodValue submits without a gate through a local method value.
func ungatedMethodValue(ctx context.Context, client *pueue.Client, reservation *taskdir.SubmissionReservation) error {
	submit := client.SubmitStagedWithGate
	return submit(ctx, reservation, nil) // want "admission/nil-gate production submission without a gate: pueue.Client).SubmitStagedWithGate"
}

// ungatedExpressionValue submits without a gate through a local method
// expression value, whose receiver shifts the arguments.
func ungatedExpressionValue(ctx context.Context, client *pueue.Client, reservation *taskdir.SubmissionReservation) error {
	submit := (*pueue.Client).SubmitStagedWithGate
	return submit(client, ctx, reservation, nil) // want "admission/nil-gate production submission without a gate: pueue.Client).SubmitStagedWithGate"
}

// claimValue claims a dedicated guard through a local method value.
func claimValue(ctx context.Context, operation *workspaceoperation.Operation) (bool, error) {
	claim := operation.Claim
	return claim(ctx, "submission.json") // want "admission/generic-claim generic claim of dedicated guard submission.json"
}

// zeroGateCopy copies a zero-value gate to a local.
func zeroGateCopy(ctx context.Context, client *pueue.Client, reservation *taskdir.SubmissionReservation) error {
	var zero pueue.SubmissionGate
	gate := zero
	return client.SubmitStagedWithGate(ctx, reservation, gate) // want "admission/nil-gate production submission without a gate: pueue.Client).SubmitStagedWithGate"
}

// overwrittenGate overwrites a valid gate with nil before submitting.
func overwrittenGate(ctx context.Context, client *pueue.Client, reservation *taskdir.SubmissionReservation) error {
	gate := pueue.SubmissionGate(submission.SubmissionGate("root"))
	gate = nil
	return client.SubmitStagedWithGate(ctx, reservation, gate) // want "admission/nil-gate production submission without a gate: pueue.Client).SubmitStagedWithGate"
}

// chainedClaim claims a dedicated guard through a chain of local aliases.
func chainedClaim(ctx context.Context, operation *workspaceoperation.Operation) (bool, error) {
	claim := operation.Claim
	again := claim
	return again(ctx, "submission.json") // want "admission/generic-claim generic claim of dedicated guard submission.json"
}

func convertedNil(ctx context.Context, client *pueue.Client, reservation *taskdir.SubmissionReservation) error {
	return client.SubmitStagedWithGate(ctx, reservation, pueue.SubmissionGate(nil)) // want "admission/nil-gate production submission without a gate: pueue.Client).SubmitStagedWithGate"
}

func convertedAlias(ctx context.Context, client *pueue.Client, reservation *taskdir.SubmissionReservation) error {
	gate := pueue.SubmissionGate(submission.SubmissionGate("root"))
	gate = pueue.SubmissionGate(nil)
	return client.SubmitStagedWithGate(ctx, reservation, pueue.SubmissionGate(gate)) // want "admission/nil-gate production submission without a gate: pueue.Client).SubmitStagedWithGate"
}
