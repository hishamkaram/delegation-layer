package taskdir

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/journalproof"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/stagename"
)

// ControlTransaction is the scoped operation lease passed to WithLock. Its
// methods remain valid until the callback returns, including while Close is
// waiting for that callback. A transaction must not be retained after the
// callback returns.
//
// The transaction owns the durability of what it verified. A record is
// visible from its link and durable only after its directory barrier, so a
// transaction proves the records it verified with one barrier after those
// reads: before its next write, and before its callback's result reaches the
// caller. An observing transaction checks records without proving them and
// cannot write; nothing it returns may authorize a durable change.
type ControlTransaction struct {
	ctx       context.Context
	d         *ControlDir
	observing bool
	mu        sync.Mutex
	idle      *sync.Cond
	open      int
	done      bool
	reads     journalproof.Reads
}

func (tx *ControlTransaction) enter() error {
	if tx == nil {
		return os.ErrClosed
	}
	tx.mu.Lock()
	defer tx.mu.Unlock()
	if tx.done || tx.d == nil {
		return os.ErrClosed
	}
	tx.open++
	return nil
}

func (tx *ControlTransaction) leave() {
	tx.mu.Lock()
	tx.open--
	if tx.open == 0 && tx.idle != nil {
		tx.idle.Broadcast()
	}
	tx.mu.Unlock()
}

func (tx *ControlTransaction) finish() {
	tx.mu.Lock()
	tx.done = true
	for tx.open > 0 {
		tx.idle.Wait()
	}
	tx.mu.Unlock()
}

// Put creates a canonical record within the enclosing WithLock transaction.
// The records the transaction verified are proven first, so a record never
// follows from one a crash could still remove.
func (tx *ControlTransaction) Put(name string, record any) (bool, error) {
	if err := tx.enter(); err != nil {
		return false, err
	}
	defer tx.leave()
	if tx.observing {
		return false, tx.requireWriting()
	}
	// MarshalJSON may itself read this transaction. Authorize the encoded
	// bytes only after those reads have joined the proof.
	data, err := recordcodec.EncodePut(name, record)
	if err != nil {
		return false, err
	}
	if err := tx.requireWriting(); err != nil {
		return false, err
	}
	return tx.d.put(tx.ctx, name, data, tx.verifyWinner, tx.IndependentNative)
}

// verifyWinner judges an existing record a transaction put met. Its read is
// counted and proven through the transaction before either verdict, so a
// failed proof latches and no verdict is decided beside it.
func (tx *ControlTransaction) verifyWinner(name string, data []byte) error {
	return tx.compareCanonical(name, data, true)
}

// requireWriting refuses an observing transaction and proves what a writing
// one verified, before the write that depends on it.
func (tx *ControlTransaction) requireWriting() error {
	if tx.observing {
		return fmt.Errorf("%w: an observing control transaction cannot write", task.ErrInvalidPermit)
	}
	tx.noteListing()
	return tx.prove()
}

// Prove makes every record read so far durable now. The transaction does
// this itself before a journal write and before it returns; a callback calls
// it before an effect outside the journal, such as writing staged bytes, that
// rests on those records. An observing transaction proves nothing, so asking
// it to is refused instead of answered as success.
func (tx *ControlTransaction) Prove() error {
	if err := tx.enter(); err != nil {
		return err
	}
	defer tx.leave()
	if tx.observing {
		return fmt.Errorf("%w: an observing control transaction cannot prove", task.ErrInvalidPermit)
	}
	tx.noteListing()
	return tx.prove()
}

// Refuse returns verdict, a refusal or conflict decided from the records this
// transaction read, only once those records are proven. A failed proof is
// returned with only the branches of verdict marked Independent, so no
// class is decided beside it. An observing transaction proves nothing and
// returns the verdict as a report.
func (tx *ControlTransaction) Refuse(verdict error) error {
	if err := tx.enter(); err != nil {
		return err
	}
	defer tx.leave()
	tx.noteListing()
	if err := tx.prove(); err != nil {
		return journalproof.Failed(err, verdict, tx.marked)
	}
	return verdict
}

// prove issues the one barrier that covers every record verified since the
// last one. An observing transaction proves nothing. After a failed proof,
// it returns that failure without another barrier.
func (tx *ControlTransaction) prove() error {
	if tx.observing {
		return nil
	}
	tx.mu.Lock()
	verified, needed, failed := tx.reads.Pending()
	tx.mu.Unlock()
	if !needed {
		return failed
	}
	err := tx.d.store.proveControlDirectory(tx.d.dir)
	tx.mu.Lock()
	defer tx.mu.Unlock()
	return tx.reads.Acknowledge(verified, err)
}

// matchCanonical checks one record's exact bytes. A match is left to be
// proven with the transaction's other reads.
func (tx *ControlTransaction) matchCanonical(name string, data []byte) error {
	return tx.compareCanonical(name, data, false)
}

// compareCanonical counts every content a comparison read, matching,
// different or oversized, before interpreting it. A disagreement is released
// only through the transaction's latched proof, as is a match when
// proveMatch asks for it. Content it could not read notes nothing.
func (tx *ControlTransaction) compareCanonical(name string, data []byte, proveMatch bool) error {
	comparison := tx.d.store.compareCanonicalControlRecord(tx.d.dir, name, data)
	if !comparison.Read {
		return prooferr.Classify(task.ErrEvidenceFault, tx.IndependentNative(comparison.Fault))
	}
	tx.noteRead()
	fault := tx.IndependentNative(comparison.Fault)
	if comparison.Verdict != nil {
		return errors.Join(tx.Refuse(comparison.Verdict), fault)
	}
	if proveMatch {
		if proofErr := tx.prove(); proofErr != nil {
			return errors.Join(proofErr, fault)
		}
	}
	return fault
}

// noteListed marks a non-empty listing, counted only once something rests
// on it.
func (tx *ControlTransaction) noteListed() {
	tx.mu.Lock()
	tx.reads.SawListing()
	tx.mu.Unlock()
}

// noteListing counts a pending listing as one positive read, so the next
// proof covers the listed entries.
func (tx *ControlTransaction) noteListing() {
	tx.mu.Lock()
	tx.reads.CountListing()
	tx.mu.Unlock()
}

// noteRead records one positive read, which the next proof must cover.
// Absence is never noted: a missing record proves nothing.
func (tx *ControlTransaction) noteRead() {
	tx.mu.Lock()
	tx.reads.CountRecord()
	tx.mu.Unlock()
}

// Read decodes a record within the enclosing transaction. A record it returns
// is a positive read: a proving transaction makes it durable before its next
// write, at Prove, and before it returns. An absent record notes nothing.
func (tx *ControlTransaction) Read(name string, record any) error {
	if err := tx.enter(); err != nil {
		return err
	}
	defer tx.leave()
	if err := tx.d.read(name, record); err != nil {
		// A record read whose content failed is still a positive read: a
		// verdict on that content needs it proven. A failure to obtain the
		// bytes decided nothing and is marked independent, whole with its
		// control fact; beside a content failure only its I/O part is.
		if recordfault.ContentFailed(err) {
			tx.noteRead()
			return recordfault.MarkCleanup(err, tx.IndependentNative)
		}
		if recordfault.IOFailed(err) {
			return tx.IndependentNative(err)
		}
		return err
	}
	tx.noteRead()
	return nil
}

// Verify checks the exact canonical bytes of an existing record under the
// enclosing leases. It never creates a record or stage. The transaction
// proves the record durable before its next write and before it returns.
func (tx *ControlTransaction) Verify(name string, record any) error {
	if err := tx.enter(); err != nil {
		return err
	}
	defer tx.leave()
	if err := recordcodec.ValidateName(name); err != nil {
		return err
	}
	data, err := recordcodec.MarshalControl(record)
	if err != nil {
		return err
	}
	return tx.matchCanonical(name, data)
}

// RecordNames lists names through this transaction's pinned directory. A
// listing is discovery: it notes no read, so it earns no proof. A caller that
// acts on a listed name reads or verifies that record.
func (tx *ControlTransaction) RecordNames() ([]string, error) {
	if err := tx.enter(); err != nil {
		return nil, err
	}
	defer tx.leave()
	names, err := tx.d.recordNamesContext(tx.ctx)
	// Only a listed entry can be removed by a crash; the transaction's own
	// lock file lists nothing.
	if err == nil && slices.ContainsFunc(names, func(name string) bool { return name != controlOperationLockName }) {
		tx.noteListed()
	}
	return names, tx.IndependentNative(err)
}

// Independent marks err as a fault this transaction established
// independently of the records it read: an I/O, cleanup, cancellation or
// external-effect failure that decided nothing about record content. A
// failed proof withholds every unmarked branch of a callback's error, so a
// fault survives it only when marked here at its origin, before it is joined
// with any verdict. Mark only such faults: never absence, a content or
// identity verdict, busy, conflict, corruption, validation, migration or
// pending decisions. It returns nil for nil, keeps err's message and
// identity, and binds the mark to this transaction.
func (tx *ControlTransaction) Independent(err error) error {
	if err == nil {
		return nil
	}
	return &independentFaultError{tx: tx, cause: err}
}

// independentFaultError is one fault marked independent by its transaction.
type independentFaultError struct {
	tx    *ControlTransaction
	cause error
}

func (f *independentFaultError) Error() string { return f.cause.Error() }
func (f *independentFaultError) Unwrap() error { return f.cause }

// markedBy reports whether tx made this mark.
func (f *independentFaultError) markedBy(tx *ControlTransaction) bool { return f.tx == tx }

// independentMark is the node-level view of a mark. The projection walks the
// error tree itself, one node at a time, so it asks each node directly
// rather than searching the node's descendants.
type independentMark interface {
	markedBy(*ControlTransaction) bool
}

// marked reports whether err itself, not a descendant, is tx's mark.
func (tx *ControlTransaction) marked(err error) bool {
	mark, ok := err.(independentMark)
	return ok && mark.markedBy(tx)
}

// IndependentNative marks a store primitive's own native fault, such as the
// I/O, close or cancellation failure of a read, a listing or a root pin,
// before any label is joined to it, and only when no cause is a finding
// about the store: so no mark encloses a protected class. A finding the same
// primitive can return, absence, a refused symlink, the evidence fault of
// unsafe metadata or an identity mismatch, is returned unmarked and is
// withheld beside a failed proof. Only a close identified by the opener
// itself can be marked separately beside such a finding.
// Label a marked fault outside the mark:
// prooferr.Classify(class, tx.IndependentNative(err)). It returns nil for nil.
func (tx *ControlTransaction) IndependentNative(err error) error {
	if !prooferr.AllErrorCauses(err, recordfault.Native) {
		return recordfault.MarkCleanup(err, tx.IndependentNative)
	}
	return tx.Independent(err)
}

// VerifyStageRecord recognizes a duplicate staging artifact only when its exact
// bytes and the named committed record both match the caller's validated value.
// It performs bounded rooted reads only: no deletion or write probe. Every
// content it reads, matching or not, is counted, so a match is proven with
// the transaction's other reads and a disagreement is released only once the
// records read are proven. Matching bytes do not by themselves prove a
// previously failed durability barrier succeeded.
func (tx *ControlTransaction) VerifyStageRecord(stageName, recordName string, record any) error {
	if err := tx.enter(); err != nil {
		return err
	}
	defer tx.leave()
	if !stagename.Recognized(stageName) {
		return task.ErrEvidenceFault
	}
	if err := recordcodec.ValidateName(recordName); err != nil {
		return err
	}
	data, err := recordcodec.MarshalControl(record)
	if err != nil {
		return err
	}
	var faults error
	for _, name := range []string{recordName, stageName} {
		comparison := tx.d.store.compareCanonicalControlRecord(tx.d.dir, name, data)
		if !comparison.Read {
			return errors.Join(faults, fmt.Errorf("control evidence %s: %w", name, tx.IndependentNative(comparison.Fault)))
		}
		tx.noteRead()
		faults = errors.Join(faults, tx.IndependentNative(comparison.Fault))
		if comparison.Verdict != nil {
			verdict := fmt.Errorf("duplicate stage disagrees with %s: %w", recordName, comparison.Verdict)
			return errors.Join(tx.Refuse(verdict), faults)
		}
	}
	return faults
}
