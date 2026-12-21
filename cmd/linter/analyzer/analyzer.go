// Package analyzer provides an analyzer that reports calls which stop the
// program in places where they should not: the built-in panic anywhere, and
// os.Exit, log.Fatal, log.Fatalf, log.Fatalln and the same methods of
// *log.Logger outside func main of package main.
//
// The analyzer is run by the command in cmd/linter through singlechecker:
//
//	go run ./cmd/linter ./...
package analyzer

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/types/typeutil"
)

// Doc is the documentation of LinterAnalyzer. Its first line is the summary
// that singlechecker prints in -help.
const Doc = `report panic, and os.Exit or log.Fatal outside func main of package main

The analyzer reports:

  - every call of the built-in panic, in any package and function;
  - every call of os.Exit, log.Fatal, log.Fatalf or log.Fatalln, except in
    func main of package main. Closures declared in the body of main inherit
    the permission, so defer func() { log.Fatal(err) }() in main is allowed.
    The Fatal, Fatalf and Fatalln methods of *log.Logger are reported as
    well, named log.Logger.Fatal and so on.

Calls are resolved by their type information, so an aliased import
(import xos "os"; xos.Exit(1)) is reported, and a method of another type that
is also named Exit or Fatal is not.

Limitation: only direct calls are checked. A call through a function value,
such as f := os.Exit; f(1), or a method value, is not reported.`

// LinterAnalyzer reports panic, and os.Exit and log.Fatal outside func main
// of package main. See Doc for the exact rules.
var LinterAnalyzer = &analysis.Analyzer{
	Name: "linteranalyzer",
	Doc:  Doc,
	Run:  run,
}

// run walks every top-level declaration of the package once. Exit calls are
// allowed only while it walks the body of func main of package main.
func run(pass *analysis.Pass) (any, error) {
	isMainPkg := pass.Pkg.Name() == "main"

	for _, f := range pass.Files {
		for _, decl := range f.Decls {
			// os.Exit and log.Fatal* are allowed only inside func main of package main,
			// including closures declared in its body.
			fd, ok := decl.(*ast.FuncDecl)
			allowExit := isMainPkg && ok && fd.Recv == nil && fd.Name.Name == "main"

			ast.Inspect(decl, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch obj := typeutil.Callee(pass.TypesInfo, call).(type) {
				case *types.Builtin:
					if obj.Name() == "panic" {
						pass.Reportf(call.Pos(), "use of built-in panic")
					}
				case *types.Func:
					if obj.Pkg() == nil || allowExit {
						return true
					}
					name := qualifiedName(obj)
					switch name {
					case "os.Exit",
						"log.Fatal", "log.Fatalf", "log.Fatalln",
						"log.Logger.Fatal", "log.Logger.Fatalf", "log.Logger.Fatalln":
						pass.Reportf(call.Pos(), "call of %s outside func main of package main", name)
					}
				}
				return true
			})
		}
	}
	return nil, nil
}

// qualifiedName returns the name of fn with its package path: os.Exit for a
// function, log.Logger.Fatal for a method, whether its receiver is a pointer
// or not.
func qualifiedName(fn *types.Func) string {
	name := fn.Pkg().Path() + "."
	if recv := fn.Signature().Recv(); recv != nil {
		t := recv.Type()
		if ptr, ok := t.(*types.Pointer); ok {
			t = ptr.Elem()
		}
		if named, ok := t.(*types.Named); ok {
			name += named.Obj().Name() + "."
		}
	}
	return name + fn.Name()
}
