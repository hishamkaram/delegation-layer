package mutation

import (
	"go/ast"
	"go/constant"
	"go/types"
	"os"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/callsite"
)

// Callee returns the registered effect call invokes, directly or
// through a local variable every assignment of which names a function, or
// nil.
func Callee(key func(types.Object) string, effects []string, info *types.Info, body *ast.BlockStmt, call *ast.CallExpr) *types.Func {
	for _, target := range callsite.Resolve(info, body, call) {
		if slices.Contains(effects, key(target.Func)) && !openOnly(info, target) {
			return target.Func
		}
	}
	return nil
}

// openOnly reports an effect call that creates and changes nothing: its
// create parameter is constant false, or its flag parameter is a constant
// without write, create, truncate or append bits, such as os.O_RDONLY.
func openOnly(info *types.Info, target callsite.Target) bool {
	params := target.Func.Signature().Params()
	for i := range params.Len() {
		if i >= len(target.Args) {
			break
		}
		tv := info.Types[target.Args[i]]
		if tv.Value == nil {
			continue
		}
		switch params.At(i).Name() {
		case "create":
			return tv.Value.Kind() == constant.Bool && !constant.BoolVal(tv.Value)
		case "flag":
			flag, exact := constant.Int64Val(constant.ToInt(tv.Value))
			return exact && flag&writingFlags == 0
		}
	}
	return false
}

// writingFlags are the open flags that create or change a file.
const writingFlags = int64(os.O_WRONLY | os.O_RDWR | os.O_CREATE | os.O_TRUNC | os.O_APPEND | os.O_EXCL)
