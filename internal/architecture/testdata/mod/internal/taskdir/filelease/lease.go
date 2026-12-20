package filelease

type LockFile struct{}

func OpenRooted() *LockFile         { return &LockFile{} }
func OpenExistingRooted() *LockFile { return &LockFile{} }
func OpenExclusiveProbe() *LockFile { return &LockFile{} }
