// Package capability keeps execution authority out of command data and views.
package capability

import (
	"go/types"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/architecture/layer"
)

const intent = "internal/app/commandinput"

// Protected separates value-only dependencies from mutation privileges.
func Protected(path string) bool {
	for _, family := range []string{intent, "internal/app/commandparser", "internal/app/response", "internal/app/responsejson", "internal/app/responsehuman", "internal/task/prooferr", "internal/boundedio", "internal/controlrecord"} {
		if layer.Within(path, family) {
			return true
		}
	}
	return false
}

// Use recognizes aliases and rejects references to handles, including embedded
// fields. Descriptors such as logdescriptor.LogDescriptor carry no authority.
func Use(module, from string, obj types.Object) string {
	switch v := obj.(type) {
	case *types.TypeName:
		return handle(module, from, v.Type())
	case *types.Func:
		sig := v.Signature()
		if recv := sig.Recv(); recv != nil {
			if msg := handle(module, from, recv.Type()); msg != "" {
				return msg
			}
		}
		for i := range sig.Results().Len() {
			if msg := handle(module, from, sig.Results().At(i).Type()); msg != "" {
				return msg
			}
		}
	}
	return ""
}

func handle(module, from string, value types.Type) string {
	value = types.Unalias(value)
	if ptr, ok := value.(*types.Pointer); ok {
		value = ptr.Elem()
	}
	t, ok := types.Unalias(value).(*types.Named)
	if !ok || t.Obj().Pkg() == nil {
		return ""
	}
	name := t.Obj().Name()
	switch strings.TrimPrefix(t.Obj().Pkg().Path(), module+"/") {
	case "internal/taskdir":
		switch name {
		case "Store", "TaskDir", "ControlDir", "ControlTransaction", "ReadOnlyStore", "AdmissionLease", "RunnerLease", "SubmissionPermit", "StartPermit", "SubmissionReservation", "Durable",
			"PathProjectCustody", "RemoteByteLease", "ConnectorContextLease", "ConnectorControlGuard":
			return "storage capability " + name
		}
	case "internal/taskdir/filelease":
		if name == "LockFile" || name == "Rooted" {
			return "storage capability " + name
		}
	case "internal/task/supervisorref":
		if name == "SupervisorRef" && layer.Within(from, intent) {
			return "execution authority " + name
		}
	case "internal/task", "internal/task/team", "internal/task/remotebinding", "internal/task/workspacebinding", "internal/task/connector",
		"internal/task/spec", "internal/task/metarecord", "internal/task/submitrecord":
		if layer.Within(from, intent) {
			switch name {
			case "RemoteBinding", "WorkspaceBinding", "TeamTarget", "TeamContext", "ConnectorContext", "TaskRecord", "MetaRecord", "SubmitRecord":
				return "execution authority " + name
			}
		}
	}
	return ""
}
