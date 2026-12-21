// Command linter runs analyzer.LinterAnalyzer, which reports panic, and os.Exit
// and log.Fatal outside func main of package main.
//
// Usage:
//
//	go run ./cmd/linter [flags] packages
//
// It prints one line per finding and exits with status 3 if there are any.
package main

import (
	"golang.org/x/tools/go/analysis/singlechecker"

	"github.com/sergezossimov0/yndx-metrics-alerting-service.git/cmd/linter/analyzer"
)

func main() {
	singlechecker.Main(analyzer.LinterAnalyzer)
}
