package journal

import (
	"bytes"
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Only explicit Stop can reestablish this exact record's durability. Passive
// Observe remains a reader and never performs the verification barrier.
type StopReader interface {
	recordSource
	VerifySchedulerHostRecordContext(context.Context, string, []byte) error
}

func AwaitStoppedFence(ctx context.Context, reader StopReader, epoch Epoch) (last protocol.StopResult, resultErr error) {
	// The stop record is create-once: the bytes one poll proved durable need
	// no second barrier when a later poll of this wait reads those exact
	// bytes again. Any other bytes are verified, whatever they decode to.
	var provenStop []byte
	for {
		observed, err := readStoppedFence(ctx, reader, epoch, &provenStop)
		if observed.Accepted || !last.Accepted {
			last = observed
		}
		if !prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, protocol.ErrPending) }) {
			return last, err
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return last, errors.Join(protocol.ErrPending, ctx.Err())
		case <-timer.C:
		}
	}
}

func readStoppedFence(ctx context.Context, reader StopReader, epoch Epoch, provenStop *[]byte) (protocol.StopResult, error) {
	result := protocol.StopResult{Status: protocol.Status{State: "stopping", Epoch: epoch.Epoch, Protocol: epoch.Protocol, BuildID: epoch.BuildID, Host: epoch.Host}}
	data, err := reader.ReadSchedulerHostRecordContext(ctx, StopName(epoch.Sequence))
	if err != nil {
		return result, interruptedReadPending(err)
	}
	record, expected, err := decodeStop(data, epoch)
	if err != nil {
		return result, err
	}
	if !bytes.Equal(data, *provenStop) {
		if err = reader.VerifySchedulerHostRecordContext(ctx, StopName(epoch.Sequence), expected); err != nil {
			return result, err
		}
		*provenStop = expected
	}
	result.Accepted, result.Status.StopAccepted, result.Status.Attempt = true, true, record.Attempt
	if err = verifyStoppedClosure(ctx, reader, epoch, record); err != nil {
		return result, err
	}
	if record.Child != (protocol.Identity{}) && !record.ChildUncertain {
		if _, err = processidentity.NewProcessRef(record.Child.PID, record.Child.StartToken); err != nil {
			return result, errors.Join(protocol.ErrIdentity, err)
		}
		result.Status.Child = &record.Child
	}
	return result, nil
}

func (s Stop) matches(epoch Epoch) bool {
	return s.RootID == epoch.RootID && s.Epoch == epoch.Epoch && s.Host == epoch.Host
}

func decodeStop(data []byte, epoch Epoch) (Stop, []byte, error) {
	var record Stop
	if err := controlrecord.DecodeStrict(data, &record); err != nil {
		return Stop{}, nil, err
	}
	if !record.matches(epoch) {
		return Stop{}, nil, protocol.ErrIdentity
	}
	expected, err := controlrecord.MarshalCanonical(record)
	return record, expected, err
}

// StopRequested checks intent only. The explicit stop owner separately
// proves closure. Unreadable or conflicting records authorize neither path.
func StopRequested(ctx context.Context, reader StopReader, epoch Epoch) (bool, error) {
	name := StopName(epoch.Sequence)
	data, err := reader.ReadSchedulerHostRecordContext(ctx, name)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, expected, err := decodeStop(data, epoch)
	if err != nil {
		return false, err
	}
	err = reader.VerifySchedulerHostRecordContext(ctx, name, expected)
	return err == nil, err
}

func verifyStoppedClosure(ctx context.Context, reader StopReader, epoch Epoch, record Stop) error {
	closure, err := reader.ReadSchedulerHostRecordContext(ctx, ClosedName(epoch.Sequence))
	if task.RecordAbsent(err) {
		return protocol.ErrPending
	}
	if err != nil {
		return interruptedReadPending(err)
	}
	var closed Closed
	if err = controlrecord.DecodeStrict(closure, &closed); err != nil {
		return err
	}
	if closed.Stop != record {
		return protocol.ErrIdentity
	}
	canonical, err := controlrecord.MarshalCanonical(closed)
	if err != nil {
		return err
	}
	return reader.VerifySchedulerHostRecordContext(ctx, ClosedName(epoch.Sequence), canonical)
}

// interruptedReadPending classifies a record read that its context
// interrupted. Such a read proves neither absence nor a fault: an ENOENT leaf
// beside only context causes is an artifact of the interrupted read, so it is
// dropped and the read is pending with its context causes. Pure absence and
// every other failure are returned unchanged.
func interruptedReadPending(err error) error {
	var interruptions []error
	interruptedOnly := prooferr.AllErrorCauses(err, func(cause error) bool {
		if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
			interruptions = append(interruptions, cause)
			return true
		}
		return task.RecordAbsent(cause)
	})
	if !interruptedOnly || len(interruptions) == 0 {
		return err
	}
	return errors.Join(append([]error{protocol.ErrPending}, interruptions...)...)
}
