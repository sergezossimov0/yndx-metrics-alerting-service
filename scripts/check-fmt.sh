#!/usr/bin/env bash
# check-fmt.sh [-w] — check that every Go file of the project is formatted
# with gofmt -s and goimports (Increment 18).
#
#	scripts/check-fmt.sh      list unformatted files, exit 1 if there are any
#	scripts/check-fmt.sh -w   format them in place
#
# Files: every *.go file git knows about or would add (tracked + untracked,
# minus .gitignore), generated ones included: after regenerating
# internal/model/metrics_easyjson.go run this script with -w.
#
# Imports are grouped as stdlib / third-party / this module (goimports -local).
# goimports is taken from PATH; without it the pinned version is run with
# go run (needs it in the module cache or network access to the proxy).
set -euo pipefail

goimports_version=v0.53.0

write=false
case "${1:-}" in
"") ;;
-w) write=true ;;
*)
	echo "usage: $0 [-w]" >&2
	exit 2
	;;
esac

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"

module=$(go list -m)

if command -v goimports >/dev/null 2>&1; then
	goimports=(goimports)
else
	goimports=(go run "golang.org/x/tools/cmd/goimports@$goimports_version")
fi

files=()
while IFS= read -r f; do
	files+=("$f")
done < <(git ls-files --cached --others --exclude-standard -- '*.go')

if [ ${#files[@]} -eq 0 ]; then
	echo "no Go files found" >&2
	exit 2
fi

if $write; then
	gofmt -s -w "${files[@]}"
	"${goimports[@]}" -local "$module" -w "${files[@]}"
	exit 0
fi

bad=$( {
	gofmt -s -l "${files[@]}"
	"${goimports[@]}" -local "$module" -l "${files[@]}"
} | sort -u)

if [ -n "$bad" ]; then
	echo "not formatted (fix with $0 -w):" >&2
	echo "$bad" >&2
	exit 1
fi

echo "all ${#files[@]} Go files are formatted (gofmt -s, goimports -local $module)"
