package filelease

type LockFile struct{}

type Opening struct{ lock *LockFile }

func (*Opening) Discard() error    { return nil }
func OpenRooted() *Opening         { return &Opening{} }
func OpenExistingRooted() *Opening { return &Opening{} }
func OpenExclusiveProbe() *Opening { return &Opening{} }
