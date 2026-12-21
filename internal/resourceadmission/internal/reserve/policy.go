package reserve

const (
	// reserveCeiling caps the memory reserve at 1 GiB.
	reserveCeiling uint64 = 1 << 30
	// reserveDivisor makes the reserve a tenth of the total.
	reserveDivisor uint64 = 10
)

// Bytes is the memory reserve for total bytes: min(1 GiB, 10%).
func Bytes(total uint64) uint64 {
	return min(reserveCeiling, total/reserveDivisor)
}
