package limits

const (
	// RequiredStreak is the number of consecutive hot samples or intervals
	// that confirm sustained pressure.
	RequiredStreak = 3
	// CPUBusyThreshold is the busy share that counts as CPU saturation.
	CPUBusyThreshold = 0.95
)
