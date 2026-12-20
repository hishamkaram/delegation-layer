package predicatefixture

import (
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func Source() predicateref.PredicateRef {
	r := predicateref.FixturePredicateRef()
	r.Version = "storage-test-v2"
	r.SHA256 = taskdigest.ComputeSHA256([]byte("storage tests only"))
	return r
}

func Recovery(adapter, version string) predicateref.PredicateRef {
	return predicateref.PredicateRef{Adapter: adapter, Mode: "read-only", Version: version, SHA256: taskdigest.ComputeSHA256([]byte(adapter + "/" + version))}
}
