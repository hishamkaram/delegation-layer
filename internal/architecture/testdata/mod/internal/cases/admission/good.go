package admission

import (
	"context"

	"example.test/fixture/internal/pueue"
	"example.test/fixture/internal/supervisor/scheduling/submission"
	"example.test/fixture/internal/taskdir"
	workspaceoperation "example.test/fixture/internal/workspace/operation"
)

// otherClaim claims an unrelated guard.
func otherClaim(ctx context.Context, operation *workspaceoperation.Operation) (bool, error) {
	return operation.Claim(ctx, "checkout.json")
}

// gated submits through the gate owner.
func gated(ctx context.Context, client *pueue.Client, reservation *taskdir.SubmissionReservation) error {
	return client.SubmitStagedWithGate(ctx, reservation, submission.SubmissionGate("root"))
}

// gateVariable passes a gate variable set from the owner.
func gateVariable(ctx context.Context, client *pueue.Client, reservation *taskdir.SubmissionReservation) error {
	var gate pueue.SubmissionGate
	gate = submission.SubmissionGate("root")
	return client.SubmitStagedWithGate(ctx, reservation, gate)
}

// submitAfterProof proves before it mutates the queue.
func submitAfterProof(ctx context.Context, dir *taskdir.ControlDir, client *pueue.Client, reservation *taskdir.SubmissionReservation) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := tx.Prove(); err != nil {
			return err
		}
		return client.SubmitStagedWithGate(ctx, reservation, submission.SubmissionGate("root"))
	})
}

const checkoutGuard = "checkout.json"

// namedClaim claims an unrelated guard through a named constant.
func namedClaim(ctx context.Context, operation *workspaceoperation.Operation) (bool, error) {
	return operation.Claim(ctx, checkoutGuard)
}

// gatedMethodExpression submits through the gate owner by method expression.
func gatedMethodExpression(ctx context.Context, client *pueue.Client, reservation *taskdir.SubmissionReservation) error {
	return (*pueue.Client).SubmitStagedWithGate(client, ctx, reservation, submission.SubmissionGate("root"))
}

// gatedMethodValue submits through a local method value with its gate.
func gatedMethodValue(ctx context.Context, client *pueue.Client, reservation *taskdir.SubmissionReservation) error {
	submit := client.SubmitStagedWithGate
	return submit(ctx, reservation, submission.SubmissionGate("root"))
}

// claimValueNamed claims an unrelated guard through a local method value.
func claimValueNamed(ctx context.Context, operation *workspaceoperation.Operation) (bool, error) {
	claim := operation.Claim
	return claim(ctx, checkoutGuard)
}

// reassignedGate replaces a nil gate with the owner's before submitting.
func reassignedGate(ctx context.Context, client *pueue.Client, reservation *taskdir.SubmissionReservation) error {
	var gate pueue.SubmissionGate
	gate = nil
	gate = submission.SubmissionGate("root")
	return client.SubmitStagedWithGate(ctx, reservation, gate)
}

func convertedGate(ctx context.Context, client *pueue.Client, reservation *taskdir.SubmissionReservation) error {
	return client.SubmitStagedWithGate(ctx, reservation, pueue.SubmissionGate(submission.SubmissionGate("root")))
}
