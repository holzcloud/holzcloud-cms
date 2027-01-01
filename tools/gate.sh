#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 holzcloud.ch
# SPDX-License-Identifier: AGPL-3.0-only
#
# The local gate. Everything ci.yml checks, run on this machine, in parallel.
#
#   tools/gate.sh           quick: format, vet, build, the generators' checks, and
#                           the tests of the packages that changed since main
#                           (plus every package that imports one of them)
#   tools/gate.sh release   the same, with every test of every package
#   tools/gate.sh tests     only the quick test selection, without the checks; what
#                           ci.yml runs on a pull request
#   tools/gate.sh race      the whole suite under the race detector, alone and
#                           slow (about ten minutes); security.yml no longer
#                           runs it every week, run it before a release if wanted
#
# Plugin modules are compiled once and cached in the user cache directory, which
# is what brought the full run from seven minutes to about two.
set -euo pipefail
cd "$(dirname "$0")/.."

mode=${1:-quick}
if [ "$mode" = race ]; then
	CGO_ENABLED=1 exec go test -race -count=1 -timeout 150m ./...
fi
export CGO_ENABLED=0
# tools/wasm and tools/licenses are only reproducible with the toolchain go.mod names.
export GOTOOLCHAIN="go$(awk '/^go /{print $2}' go.mod)"
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
fail=0

step() { # name command...
	local name=$1; shift
	( if "$@" >"$out/$name.log" 2>&1; then echo ok >"$out/$name.res"; else echo fail >"$out/$name.res"; fi ) &
}

unformatted=$(gofmt -l . 2>/dev/null | grep -v '^build/' || true)
if [ -n "$unformatted" ]; then echo "not gofmt-formatted:"; echo "$unformatted"; fail=1; fi

go build ./... || fail=1

if [ "$mode" != tests ]; then
step vet go vet ./...
step english go run ./tools/english
step wasm go run ./tools/wasm -check
step headers go run ./tools/headers -check
step cites go run ./tools/cites -check
step assembled go run ./tools/assembled -check
step themewords go run ./tools/themewords -check
step licenses go run ./tools/licenses -check
step i18n go run ./tools/i18n
fi

pkgs=./...
if [ "$mode" != release ]; then
	# Without a base there is nothing to compare with, so everything is tested.
	base=$(git merge-base HEAD origin/main 2>/dev/null || true)
	changed=$( { git diff --name-only "${base:-HEAD}"; git ls-files --others --exclude-standard; } | sort -u)
	# Anything embedded (templates, migrations, assets, plugin modules) or any
	# module-wide file can reach every package, so the quick run then tests all.
	if [ -n "$base" ] && ! echo "$changed" | grep -qE '(^|/)(templates|migrations|assets|testdata|lang)/|^go\.(mod|sum)$|^plugins/|^sdk/|^\.github/|\.wasm$'; then
		pkgs=$(go list -f '{{.ImportPath}}|{{.Dir}}|{{join .Deps " "}}' ./... | CHANGED="$changed" ROOT="$PWD/" python3 -I -c '
import os, sys
root = os.environ["ROOT"]
dirs = {os.path.dirname(f) for f in os.environ["CHANGED"].split("\n") if f.endswith((".go", ".sql", ".html", ".json", ".md", ".css", ".txt"))}
rows = [l.rstrip("\n").split("|") for l in sys.stdin]
hit = {r[0] for r in rows if r[1].removeprefix(root) in dirs}
print(" ".join(sorted(r[0] for r in rows if r[0] in hit or hit & set(r[2].split()))))
')
	fi
fi

if [ -n "${pkgs// /}" ]; then
	echo "tests: $pkgs" | cut -c1-200
	go test -count=1 -timeout 20m $pkgs >"$out/test.log" 2>&1 || fail=1
	grep -v "no test files" "$out/test.log" || true
else
	echo "tests: nothing changed"
fi

wait
for r in "$out"/*.res; do
	[ -e "$r" ] || continue
	n=$(basename "$r" .res)
	if [ "$(cat "$r")" = ok ]; then echo "ok    $n"; else echo "FAIL  $n"; sed 's/^/      /' "$out/$n.log" | tail -15; fail=1; fi
done
[ $fail = 0 ] && echo "gate ($mode): green" || { echo "gate ($mode): RED"; exit 1; }
