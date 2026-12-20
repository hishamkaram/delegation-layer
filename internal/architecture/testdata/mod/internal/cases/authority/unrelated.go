package authority

import "example.test/fixture/internal/taskdir"

type unrelated struct{}

func (unrelated) Independent(err error) error { return err }

func matchingName() rawMark { return unrelated{} }

func consumeProof(tx *taskdir.ControlTransaction) interface{ Refuse(error) error } { return tx }
