package analyzer

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

func TestLinterAnalyzer(t *testing.T) {
	// mainpkg: package main with helpers, methods, closures and panic.
	// lib: non-main package with func main, aliased imports and an indirect call.
	results := analysistest.Run(t, analysistest.TestData(), LinterAnalyzer, "mainpkg", "lib")

	// Print the reported diagnostics; visible with go test -v.
	for _, r := range results {
		for _, d := range r.Diagnostics {
			t.Logf("%s: %s", r.Pass.Fset.Position(d.Pos), d.Message)
		}
	}
}
