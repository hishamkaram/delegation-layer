package authority // want "ownership/mark taskdir.ControlTransaction).Independent exposed through an interface" "ownership/mark taskdir.ControlTransaction).IndependentNative exposed through an interface"

import "example.test/fixture/internal/taskdir"

type (
	rawMark  interface{ Independent(error) error }
	embedded interface{ rawMark }
	wrapped  struct{ *taskdir.ControlTransaction }
)

func erased(tx *taskdir.ControlTransaction) embedded { return tx }

func throughArgument(tx *taskdir.ControlTransaction, use func(interface{ IndependentNative(error) error })) {
	use(wrapped{tx})
}
