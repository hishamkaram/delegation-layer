// Package wrapformat selects the errors wrapped by a fmt.Errorf call.
package wrapformat

import (
	"go/ast"
	"go/constant"
	"go/types"
	"strings"
)

// Operands returns the operands fmt.Errorf wraps with %w, given its
// format and arguments. A format that is not a constant, or arguments
// spread from an unknown slice, wraps, conservatively, every operand.
func Operands(info *types.Info, args []ast.Expr, indexes map[int]ast.Expr, opaque bool) []ast.Expr {
	if len(args) < 2 {
		return nil
	}
	tv := info.Types[args[0]]
	if opaque || tv.Value == nil || tv.Value.Kind() != constant.String {
		return args[1:]
	}
	var operands []ast.Expr
	for _, index := range wrapVerbIndexes(constant.StringVal(tv.Value)) {
		if indexes != nil {
			if operand := indexes[index]; operand != nil {
				operands = append(operands, operand)
			}
		} else if index >= 0 && index < len(args)-1 {
			operands = append(operands, args[1+index])
		}
	}
	return operands
}

// wrapVerbIndexes returns the argument index consumed by each %w verb,
// honoring %% and explicit [n] argument indexes.
func wrapVerbIndexes(format string) []int {
	var result []int
	arg := 0
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		var verb byte
		i, verb, arg = scanVerb(format, i+1, arg)
		if verb == 'w' {
			result = append(result, arg)
		}
		if verb != 0 && verb != '%' {
			arg++
		}
	}
	return result
}

// scanVerb reads the flags, width, precision and explicit argument index of
// one verb starting at i; it returns the verb's position, the verb (0 at the
// end of format) and the argument it consumes. A * width or precision
// consumes the current argument, as fmt does.
func scanVerb(format string, i, arg int) (int, byte, int) {
	for ; i < len(format) && strings.IndexByte("+-# 0123456789.*[]", format[i]) >= 0; i++ {
		if format[i] == '*' {
			arg++
			continue
		}
		if format[i] != '[' {
			continue
		}
		end := strings.IndexByte(format[i:], ']')
		if end <= 0 {
			continue
		}
		if n, ok := parseIndex(format[i+1 : i+end]); ok {
			arg = n - 1
		}
		i += end
	}
	if i >= len(format) {
		return i, 0, arg
	}
	return i, format[i], arg
}

func parseIndex(s string) (int, bool) {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
	}
	return n, n > 0
}
