package prooforder

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/assignment"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/callsite"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/mutation"
)

// Policy names the canonical journal methods and the effects requiring proof.
type Policy struct {
	Key                        func(types.Object) string
	Transaction, Prove, Refuse string
	Effects                    []string
}

type Violation struct {
	Position    token.Pos
	Effect      *types.Func
	Transaction string
}

// Check requires that a function holding a transaction proves its reads
// before an effect outside the journal: for every transaction it holds, a
// checked tx.Prove() on that transaction must precede the effect on every
// path, after the transaction's latest read before it. Any call that
// receives the transaction, as receiver or argument, is a read, and so is
// entry for a transaction a declared function receives or a literal
// captures: its caller may have read through it. A literal's own
// transaction parameter is its runner's fresh transaction. Each function
// literal is its own body.
func (p Policy) Check(info *types.Info, decl *ast.FuncDecl) []Violation {
	findings := p.bodyEffects(info, decl.Type, decl.Body, false)
	ast.Inspect(decl.Body, func(n ast.Node) bool {
		if lit, ok := n.(*ast.FuncLit); ok {
			findings = append(findings, p.bodyEffects(info, lit.Type, lit.Body, true)...)
		}
		return true
	})
	return findings
}

func (p Policy) bodyEffects(info *types.Info, ftype *ast.FuncType, body *ast.BlockStmt, literal bool) []Violation {
	params := p.transactionParams(info, ftype)
	parents, txs, effects := p.effectSites(info, body, params)
	var findings []Violation
	for _, effect := range effects {
		for _, tx := range txs {
			fresh := literal && slices.Contains(params, tx)
			latest := p.latestRead(info, body, tx, effect.End(), fresh)
			if latest.IsValid() && !p.provenBefore(info, parents, body, tx, latest, effect) {
				findings = append(findings, Violation{Position: effect.Pos(), Effect: mutation.Callee(p.Key, p.Effects, info, body, effect), Transaction: tx.name})
				break
			}
		}
	}
	return findings
}

// effectSites walks body outside nested literals: it returns each node's
// parent, the transactions body holds, params first, and its effect calls.
func (p Policy) effectSites(info *types.Info, body *ast.BlockStmt, params []txRef) (map[ast.Node]ast.Node, []txRef, []*ast.CallExpr) {
	parents := map[ast.Node]ast.Node{}
	txs := slices.Clone(params)
	var effects []*ast.CallExpr
	var stack []ast.Node
	ast.Inspect(body, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		if _, isLit := n.(*ast.FuncLit); isLit {
			return false
		}
		if len(stack) > 0 {
			parents[n] = stack[len(stack)-1]
		}
		stack = append(stack, n)
		if tx, ok := p.heldTransaction(info, n, parents[n]); ok && !slices.Contains(txs, tx) {
			txs = append(txs, tx)
		}
		if call, ok := n.(*ast.CallExpr); ok && mutation.Callee(p.Key, p.Effects, info, body, call) != nil {
			effects = append(effects, call)
		}
		return true
	})
	return parents, txs, effects
}

// heldTransaction returns the transaction n names: a variable, or a field
// such as session.tx, one transaction per receiver, so a.tx and b.tx
// differ. The field name inside its selector, parent, names none alone.
func (p Policy) heldTransaction(info *types.Info, n, parent ast.Node) (txRef, bool) {
	var expr ast.Expr
	switch x := n.(type) {
	case *ast.Ident:
		if sel, isSel := parent.(*ast.SelectorExpr); isSel && sel.Sel == x {
			return txRef{}, false
		}
		expr = x
	case *ast.SelectorExpr:
		expr = x
	default:
		return txRef{}, false
	}
	if !p.IsTransaction(info.TypeOf(expr)) {
		return txRef{}, false
	}
	return transactionRef(info, expr)
}

// transactionParams returns the named transaction parameters of ftype.
func (p Policy) transactionParams(info *types.Info, ftype *ast.FuncType) []txRef {
	var result []txRef
	for _, field := range ftype.Params.List {
		for _, name := range field.Names {
			if v, ok := info.Defs[name].(*types.Var); ok && p.IsTransaction(v.Type()) {
				result = append(result, txRef{root: v, name: v.Name()})
			}
		}
	}
	return result
}

func (p Policy) IsTransaction(t types.Type) bool {
	ptr, ok := types.Unalias(t).(*types.Pointer)
	if !ok {
		return false
	}
	named, isNamed := types.Unalias(ptr.Elem()).(*types.Named)
	return isNamed && p.Key(named.Obj()) == p.Transaction
}

// latestRead counts calls completed before the effect, including the calls
// evaluating its receiver and arguments. The effect itself and calls
// enclosing it complete too late. A read is
// a call that receives tx other than its proof or refusal, as an argument,
// as its receiver, or as the receiver bound into a method value it calls
// through a local variable (`read := tx.Read; read(...)`), else body's
// entry, or no position for a fresh transaction not read yet.
func (p Policy) latestRead(info *types.Info, body *ast.BlockStmt, tx txRef, pos token.Pos, fresh bool) token.Pos {
	latest := body.Pos()
	if fresh {
		latest = token.NoPos
	}
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || call.End() >= pos || call.End() < latest || info.Types[call.Fun].IsType() {
			return true
		}
		if callee := callsite.Callee(info, call); callee != nil && (p.Key(callee) == p.Prove || p.Key(callee) == p.Refuse) {
			return true
		}
		receives := slices.ContainsFunc(call.Args, func(arg ast.Expr) bool { return refersTo(info, arg, tx) })
		if slices.ContainsFunc(callsite.BoundReceivers(info, body, call), func(recv ast.Expr) bool { return refersTo(info, recv, tx) }) {
			receives = true
		}
		if receives {
			latest = call.End()
		}
		return true
	})
	return latest
}

// proves reports call as tx.Prove().
func (p Policy) proves(info *types.Info, call *ast.CallExpr, tx txRef) bool {
	callee := callsite.Callee(info, call)
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	return callee != nil && ok && p.Key(callee) == p.Prove && refersTo(info, sel.X, tx)
}

// txRef is one transaction: a variable, or a field path from a root
// variable, such as s.tx. The same field of two receivers, a.tx and b.tx,
// is two transactions; a path from no variable, such as f().tx, has no root
// and is identified by its text.
type txRef struct {
	root types.Object
	path string
	name string
}

// transactionRef resolves a variable, a qualified package variable or a
// field selector chain to its transaction identity.
func transactionRef(info *types.Info, expr ast.Expr) (txRef, bool) {
	switch e := callsite.Unconverted(info, expr).(type) {
	case *ast.Ident:
		v, ok := info.Uses[e].(*types.Var)
		if !ok {
			return txRef{}, false
		}
		return txRef{root: v, name: e.Name}, true
	case *ast.SelectorExpr:
		if selection := info.Selections[e]; selection == nil {
			v, ok := info.Uses[e.Sel].(*types.Var)
			if !ok {
				return txRef{}, false
			}
			return txRef{root: v, name: types.ExprString(e)}, true
		} else if selection.Kind() != types.FieldVal {
			return txRef{}, false
		}
		base, ok := transactionRef(info, e.X)
		if !ok {
			base = txRef{path: types.ExprString(e.X)}
		}
		return txRef{root: base.root, path: base.path + "." + e.Sel.Name, name: types.ExprString(e)}, true
	}
	return txRef{}, false
}

// refersTo reports expr naming tx.
func refersTo(info *types.Info, expr ast.Expr, tx txRef) bool {
	ref, ok := transactionRef(info, expr)
	return ok && ref.root == tx.root && ref.path == tx.path
}

// provenBefore reports a checked proof of tx after latest that every path
// to effect passes: a statement preceding effect's statement in effect's
// block or an enclosing block of body. A proof is checked by
// `if err := tx.Prove(); err != nil { return ... }`, or by assigning it and
// returning on its error in a later statement before effect.
func (p Policy) provenBefore(info *types.Info, parents map[ast.Node]ast.Node, body *ast.BlockStmt, tx txRef, latest token.Pos, effect ast.Node) bool {
	for child := effect; child != body; child = parents[child] {
		stmts := assignment.BlockStatements(parents[child])
		i := slices.IndexFunc(stmts, func(s ast.Stmt) bool { return s == child })
		if i < 0 {
			continue
		}
		for j, stmt := range stmts[:i] {
			if stmt.Pos() > latest && p.checkedProof(info, tx, stmt, stmts[j+1:i]) {
				return true
			}
		}
	}
	return false
}

// checkedProof reports stmt proving tx with its failure checked: an if
// statement `if tx.Prove() != nil` or `if err := tx.Prove(); err != nil`
// whose body returns, or `err := tx.Prove()` followed in later by
// `if err != nil` whose body returns, with err not written between them,
// even inside a nested block. Any other condition, such as err == nil, is
// no check.
func (p Policy) checkedProof(info *types.Info, tx txRef, stmt ast.Stmt, later []ast.Stmt) bool {
	if ifStmt, ok := stmt.(*ast.IfStmt); ok {
		checked := failureOperand(info, ifStmt.Cond)
		if checked == nil || !returns(ifStmt.Body) {
			return false
		}
		if call, isCall := checked.(*ast.CallExpr); isCall {
			return ifStmt.Init == nil && p.proves(info, call, tx)
		}
		result := assignment.Variable(info, checked)
		return result != nil && ifStmt.Init != nil && p.provingAssignment(info, tx, ifStmt.Init) == result
	}
	result := p.provingAssignment(info, tx, stmt)
	if result == nil {
		return false
	}
	for _, s := range later {
		if check, isIf := s.(*ast.IfStmt); isIf && check.Init == nil && assignment.Variable(info, failureOperand(info, check.Cond)) == result && returns(check.Body) {
			return true
		}
		if assignment.Writes(info, s, result) {
			return false
		}
	}
	return false
}

// provingAssignment returns the variable stmt assigns tx.Prove() to, or nil.
func (p Policy) provingAssignment(info *types.Info, tx txRef, stmt ast.Stmt) *types.Var {
	assign, ok := stmt.(*ast.AssignStmt)
	if !ok || len(assign.Rhs) != 1 || len(assign.Lhs) != 1 {
		return nil
	}
	call, isCall := ast.Unparen(assign.Rhs[0]).(*ast.CallExpr)
	if !isCall || !p.proves(info, call, tx) {
		return nil
	}
	return assignment.Variable(info, assign.Lhs[0])
}

// failureOperand returns x of a condition `x != nil` or `nil != x`, or nil.
func failureOperand(info *types.Info, cond ast.Expr) ast.Expr {
	binary, ok := ast.Unparen(cond).(*ast.BinaryExpr)
	if !ok || binary.Op != token.NEQ {
		return nil
	}
	switch {
	case info.Types[binary.Y].IsNil():
		return ast.Unparen(binary.X)
	case info.Types[binary.X].IsNil():
		return ast.Unparen(binary.Y)
	}
	return nil
}

// returns reports a block that ends in a return.
func returns(block *ast.BlockStmt) bool {
	if len(block.List) == 0 {
		return false
	}
	_, ok := block.List[len(block.List)-1].(*ast.ReturnStmt)
	return ok
}
