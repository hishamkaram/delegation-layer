package metarecord

import "example.test/fixture/internal/task/supervisorref"

type MetaRecord struct{ SupervisorConfig supervisorref.SupervisorRef }
