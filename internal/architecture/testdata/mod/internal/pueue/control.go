// Package pueue is the fixture's private supervisor store.
package pueue

import (
	"context"
	"errors"
	"fmt"

	"example.test/fixture/internal/task/prooferr"

	"example.test/fixture/internal/pueue/internal/binding"
	"example.test/fixture/internal/taskdir"
)

// ErrBinding re-exports the protocol class.
var ErrBinding = binding.ErrBinding

func acknowledgePrivateDirectory(base string) error {
	if base == "" {
		return fmt.Errorf("%w: private barrier", prooferr.ErrUncertainDurability)
	}
	return nil
}

func publishPrivateRecord(base string) error {
	return acknowledgePrivateDirectory(base)
}

func readPrivateRecord(base string) error {
	if base == "" {
		return fmt.Errorf("read %s", base)
	}
	return nil
}

// AcknowledgePrivateSubmissionAuthority proves the private submission authority.
func AcknowledgePrivateSubmissionAuthority(stateRoot string) error {
	return acknowledgePrivateDirectory(stateRoot)
}

// SubmissionGate authorizes one submission.
type SubmissionGate func(context.Context) error

// Client submits staged tasks.
type Client struct{ root string }

func (c *Client) stagedAdd(ctx context.Context, consume func(context.Context) error) error {
	return consume(ctx)
}

func (c *Client) addStagedAfterGate(ctx context.Context, gate SubmissionGate, consume func(context.Context) error) error {
	if err := gate(ctx); err != nil {
		return err
	}
	return c.stagedAdd(ctx, consume)
}

// SubmitStagedWithGate submits a reserved task.
func (c *Client) SubmitStagedWithGate(ctx context.Context, reservation *taskdir.SubmissionReservation, gate SubmissionGate) error {
	return c.submitStagedLocked(ctx, reservation, gate)
}

func (c *Client) submitStagedLocked(ctx context.Context, reservation *taskdir.SubmissionReservation, gate SubmissionGate) error {
	switch {
	case gate == nil:
		// A registered caller still may not publish the marker itself.
		return reservation.PublishAndConsumeContext(ctx) // want "admission/marker-owner taskdir.SubmissionReservation).PublishAndConsumeContext referenced outside its owners: the submission marker is published only by the final-consume callback"
	case reservation.ID == "converted-now":
		return SubmissionGate(func(ctx context.Context) error {
			return reservation.PublishAndConsumeContext(ctx) // want "admission/marker-owner taskdir.SubmissionReservation).PublishAndConsumeContext referenced outside its owners: the submission marker is published only by the final-consume callback"
		})(ctx)
	case reservation.ID == "converted-method":
		return SubmissionGate(reservation.PublishAndConsumeContext)(ctx) // want "admission/marker-owner taskdir.SubmissionReservation).PublishAndConsumeContext referenced outside its owners: the submission marker is published only by the final-consume callback"
	case reservation.ID == "converted-later":
		return c.addStagedAfterGate(ctx, gate, SubmissionGate(func(ctx context.Context) error {
			return reservation.PublishAndConsumeContext(ctx)
		}))
	case reservation.ID == "now":
		// An immediately invoked literal publishes where it stands.
		return func() error { return reservation.PublishAndConsumeContext(ctx) }() // want "admission/marker-owner taskdir.SubmissionReservation).PublishAndConsumeContext referenced outside its owners: the submission marker is published only by the final-consume callback"
	case reservation.ID == "alias":
		// So does a method value called through a local variable.
		publish := reservation.PublishAndConsumeContext // want "admission/marker-owner taskdir.SubmissionReservation).PublishAndConsumeContext referenced outside its owners: the submission marker is published only by the final-consume callback"
		return publish(ctx)
	case reservation.ID == "eager-literal":
		// A literal bound to a variable that is also invoked runs where
		// it is invoked, though the gate owner receives it too.
		consume := func(ctx context.Context) error {
			return reservation.PublishAndConsumeContext(ctx) // want "admission/marker-owner taskdir.SubmissionReservation).PublishAndConsumeContext referenced outside its owners: the submission marker is published only by the final-consume callback"
		}
		if err := consume(ctx); err != nil {
			return err
		}
		return c.addStagedAfterGate(ctx, gate, consume)
	case reservation.ID == "bound-literal":
		// A literal bound to a variable used only as the gate owner's
		// argument is the final-consume callback.
		consume := func(ctx context.Context) error { return reservation.PublishAndConsumeContext(ctx) }
		return c.addStagedAfterGate(ctx, gate, consume)
	case reservation.ID == "chained":
		// So does a method value called through a chain of local aliases.
		publish := reservation.PublishAndConsumeContext // want "admission/marker-owner taskdir.SubmissionReservation).PublishAndConsumeContext referenced outside its owners: the submission marker is published only by the final-consume callback"
		again := publish
		return again(ctx)
	case reservation.ID == "chained-callback":
		// A chain of aliases handed only to the gate owner is the
		// final-consume callback.
		publish := reservation.PublishAndConsumeContext
		consume := publish
		return c.addStagedAfterGate(ctx, gate, consume)
	case reservation.ID == "later":
		// A literal or a method value handed to the gate owner is the
		// final-consume callback.
		consume := reservation.PublishAndConsumeContext
		return c.addStagedAfterGate(ctx, gate, consume)
	}
	return c.addStagedAfterGate(ctx, gate, func(ctx context.Context) error { return reservation.PublishAndConsumeContext(ctx) })
}

// rogueAdd bypasses the shared staged-add owner.
func (c *Client) rogueAdd(ctx context.Context, consume func(context.Context) error) error {
	return c.stagedAdd(ctx, consume) // want "admission/staged-add-owner pueue.Client).stagedAdd referenced outside its owners: only the shared staged-add owner sequences gate, lease, consume and add"
}

// readThenBind is the bad upgrade twin inside the store package.
func readThenBind(base string) error {
	writeErr := publishPrivateRecord(base)
	if readErr := readPrivateRecord(base); readErr != nil {
		return errors.Join(writeErr, readErr, ErrBinding) // want "classify/compose protocol.ErrBinding composed beside dynamic writeErr outside prooferr.Classify"
	}
	return writeErr
}
