package architecture

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/callsite"

	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/typedsource"

	"golang.org/x/tools/go/packages"
)

// program is one type-checked load of a module: every production package
// with syntax and type information, plus the indexes the rules share.
type program struct {
	files   []typedsource.File
	fset    *token.FileSet
	module  string
	dir     string
	pkgs    []*packages.Package
	objects map[string]types.Object
	funcs   map[string]*funcDecl
	aliases map[string]string
	// values are package-level variables' initializers.
	values map[types.Object]ast.Expr
	// constructors records direct initializer calls by variable identity.
	constructors map[string]string
	initializers map[*token.File]*funcDecl
}

// funcDecl is one declared function or method with its package. The
// package-level variable initializers of one file, which run at package
// initialization, are checked as one synthesized function.
type funcDecl struct {
	key  string
	decl *ast.FuncDecl
	pkg  *packages.Package
}

// loadProgram loads every package of the module rooted at dir. A load or
// type error fails the load: a partial program cannot prove an absence. The
// load never rewrites go.mod or go.sum; the caller's other GOFLAGS apply.
func loadProgram(dir string) (*program, error) {
	sources, err := typedsource.Load(dir)
	if err != nil {
		return nil, err
	}
	pkgs := sources.Production
	p := &program{
		files:        sources.Files,
		fset:         pkgs[0].Fset,
		module:       pkgs[0].Module.Path,
		dir:          pkgs[0].Module.Dir,
		pkgs:         pkgs,
		objects:      map[string]types.Object{},
		funcs:        map[string]*funcDecl{},
		aliases:      map[string]string{},
		values:       map[types.Object]ast.Expr{},
		constructors: map[string]string{},
		initializers: map[*token.File]*funcDecl{},
	}
	p.index()
	return p, nil
}

func (p *program) index() {
	for _, pkg := range p.pkgs {
		p.indexScope(pkg.Types.Scope())
		for _, file := range pkg.Syntax {
			p.indexFile(pkg, file)
		}
	}
	p.resolveAliasChains()
}

func (p *program) indexScope(scope *types.Scope) {
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		p.objects[p.key(obj)] = obj
		typeName, ok := obj.(*types.TypeName)
		if !ok || typeName.IsAlias() {
			continue
		}
		named, ok := typeName.Type().(*types.Named)
		if !ok {
			continue
		}
		for i := range named.NumMethods() {
			method := named.Method(i)
			p.objects[p.key(method)] = method
		}
	}
}

func (p *program) indexFile(pkg *packages.Package, file *ast.File) {
	var initializers []ast.Stmt
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			obj, ok := pkg.TypesInfo.Defs[d.Name].(*types.Func)
			if ok && d.Body != nil {
				key := p.key(obj)
				if d.Recv == nil && d.Name.Name == "init" {
					// A package may declare many init functions, even in one
					// file; each is keyed by its source position.
					position := p.fset.Position(d.Pos())
					key += " " + filepath.Base(position.Filename) + ":" + strconv.Itoa(position.Line)
				}
				p.funcs[key] = &funcDecl{key: key, decl: d, pkg: pkg}
			}
		case *ast.GenDecl:
			p.indexAliases(pkg, d)
			initializers = append(initializers, packageInitializers(d)...)
		}
	}
	if len(initializers) > 0 {
		key := p.relPath(pkg.Types) + ".<initializers " + filepath.Base(p.fset.Position(file.Pos()).Filename) + ">"
		decl := &ast.FuncDecl{Name: ast.NewIdent("init"), Type: &ast.FuncType{Params: &ast.FieldList{}}, Body: &ast.BlockStmt{List: initializers}}
		p.funcs[key] = &funcDecl{key: key, decl: decl, pkg: pkg}
		p.initializers[p.fset.File(file.Pos())] = p.funcs[key]
	}
}

// sourceOf keeps the declaring package's type information when a rule
// follows a qualified variable to a literal declared in another package.
func (p *program) sourceOf(fn *funcDecl, expr ast.Expr) *funcDecl {
	if expr != nil && fn.pkg.TypesInfo.TypeOf(expr) == nil {
		if owner := p.initializers[p.fset.File(expr.Pos())]; owner != nil {
			return owner
		}
	}
	return fn
}

// packageInitializers returns a package-level declaration's variable
// initializers as statements, so the rules read the code they run.
func packageInitializers(decl *ast.GenDecl) []ast.Stmt {
	if decl.Tok != token.VAR {
		return nil
	}
	var result []ast.Stmt
	for _, spec := range decl.Specs {
		if value, ok := spec.(*ast.ValueSpec); ok {
			for _, expr := range value.Values {
				result = append(result, &ast.ExprStmt{X: expr})
			}
		}
	}
	return result
}

// indexAliases records package variables' initializers and those initialized
// from another variable, such as a facade re-export
// `ErrBinding = binding.ErrBinding`, so a rule resolves the re-export to the
// declaration it copies.
func (p *program) indexAliases(pkg *packages.Package, decl *ast.GenDecl) {
	if decl.Tok != token.VAR {
		return
	}
	for _, spec := range decl.Specs {
		value, ok := spec.(*ast.ValueSpec)
		if !ok || len(value.Values) != len(value.Names) {
			continue
		}
		for i, name := range value.Names {
			object := pkg.TypesInfo.Defs[name]
			init := callsite.Unconverted(pkg.TypesInfo, value.Values[i])
			p.values[object] = init
			if call, ok := init.(*ast.CallExpr); ok {
				if fn := callsite.Callee(pkg.TypesInfo, call); fn != nil {
					p.constructors[p.key(object)] = p.key(fn)
				}
			}
			target := callsite.Object(pkg.TypesInfo, init)
			if _, isVar := target.(*types.Var); isVar {
				p.aliases[p.key(object)] = p.key(target)
			}
		}
	}
}

func (p *program) resolveAliasChains() {
	for from := range p.aliases {
		seen := map[string]bool{from: true}
		to := p.aliases[from]
		for next, ok := p.aliases[to]; ok && !seen[next]; next, ok = p.aliases[to] {
			seen[to] = true
			to = next
		}
		p.aliases[from] = to
	}
}

// key is the module-relative identity of a package-level object or method,
// stable across the loads of one program.
func (p *program) key(obj types.Object) string {
	if obj == nil {
		return ""
	}
	if fn, ok := obj.(*types.Func); ok {
		return p.relative(fn.Origin().FullName())
	}
	if v, ok := obj.(*types.Var); ok {
		obj = v.Origin()
	}
	if obj.Pkg() == nil {
		return obj.Name()
	}
	return p.relative(obj.Pkg().Path() + "." + obj.Name())
}

func (p *program) relative(name string) string {
	return strings.ReplaceAll(name, p.module+"/", "")
}

// canonical resolves a re-exported variable to the declaration it copies.
func (p *program) canonical(obj types.Object) string {
	key := p.key(obj)
	if target, ok := p.aliases[key]; ok {
		return target
	}
	return key
}

// lookup resolves a registered module-relative or standard-library key.
func (p *program) lookup(key string) (types.Object, bool) {
	obj, ok := p.objects[key]
	if ok {
		return obj, true
	}
	if recv, method, isMethod := strings.Cut(strings.TrimPrefix(key, "("), ")."); isMethod {
		return p.lookupMethod(recv, method)
	}
	pkgPath, name, found := cutLast(key, ".")
	if !found {
		return nil, false
	}
	var result types.Object
	packages.Visit(p.pkgs, nil, func(pkg *packages.Package) {
		if result == nil && pkg.Types != nil && pkg.PkgPath == pkgPath {
			result = pkg.Types.Scope().Lookup(name)
		}
	})
	return result, result != nil
}

// lookupMethod resolves a method of a dependency's named type, such as
// `(*os.Root).Mkdir` or the interface method `(io/fs.FS).Open`; module
// methods are indexed by key. An addressable lookup on the named type finds
// pointer-receiver methods too.
func (p *program) lookupMethod(recv, method string) (types.Object, bool) {
	typeName, ok := p.lookup(strings.TrimPrefix(recv, "*"))
	if !ok {
		return nil, false
	}
	named, ok := typeName.Type().(*types.Named)
	if !ok {
		return nil, false
	}
	obj, _, _ := types.LookupFieldOrMethod(named, true, named.Obj().Pkg(), method)
	fn, ok := obj.(*types.Func)
	return fn, ok && p.key(fn) == "("+recv+")."+method
}

func cutLast(s, sep string) (before, after string, found bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

// position renders a position relative to the module root.
func (p *program) position(pos token.Pos) string {
	position := p.fset.Position(pos)
	rel, err := filepath.Rel(p.dir, position.Filename)
	if err != nil {
		rel = position.Filename
	}
	return fmt.Sprintf("%s:%d", filepath.ToSlash(rel), position.Line)
}

// relPath is the module-relative package path of pkg.
func (p *program) relPath(pkg *types.Package) string {
	return strings.TrimPrefix(strings.TrimPrefix(pkg.Path(), p.module), "/")
}

// sortedFuncs returns the declared functions in a stable order.
func (p *program) sortedFuncs() []*funcDecl {
	result := make([]*funcDecl, 0, len(p.funcs))
	for _, fn := range p.funcs {
		result = append(result, fn)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].key < result[j].key })
	return result
}
