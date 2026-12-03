#!/bin/sh
# Prints the packages whose tests one side of CI runs, one import path a line:
# "allocator", the target allocator (cmd/pue-allocator and internal/allocator
# with what is under it), or "exporter", every other package of the module but
# test/repository, the repository's own checks, which CI tests on their own.
# The exporter's side is also listed in two parts, which CI runs under the
# race detector in two jobs, since one would be its longest: "exporter-core",
# internal/exporter alone, and "exporter-rest", every other package of the
# side.
# "discovery-rules", given the build tags with discovery_rules, lists the
# packages whose tests link the discovery rules (internal/discovery/rules)
# in that build, test/repository but its own: the packages whose tests can
# come out otherwise with the tag. Every other package compiles to the same
# code with it or without it, and the default build has run its tests.
# A second argument gives the build tags the packages are listed with, so a
# package a build with those tags compiles nothing of is left out rather than
# named to go test, which would fail on it. A build that selects its request
# types (select_request_types) has the packages of the types it leaves out,
# internal/fetch/<name>, left out too: they build with any tags, so their
# tests would run again in every type's build, to the same result as in the
# build that has the type.
#
#   go test $(sh tools/ci-packages.sh allocator)
#   go test -tags "$tags" $(sh tools/ci-packages.sh exporter "$tags")
#
# A new package lands on the exporter's side unless it is under the
# allocator's directories. Selecting no package is an error, not an empty
# list, which go test would read as the package in the current directory.
# Run it from the repository root.
set -eu

side="${1:-}"
tags="${2:-}"

module="$(go list -m)"
allocator="^${module}/(cmd/pue-allocator|internal/allocator)(/.*)?\$"
repository="^${module}/test/repository\$"
core="^${module}/internal/exporter\$"
packages="$(go list -tags "$tags" ./...)"
case ",${tags}," in
*,select_request_types,*)
	for file in internal/requesttypes/*.go; do
		name="$(basename "$file" .go)"
		# http is internal/fetch itself; doc.go is the package's comment.
		if [ "$name" = doc ] || [ "$name" = http ]; then
			continue
		fi
		case ",${tags}," in
		*",request_type_${name},"*) ;;
		*) packages="$(printf '%s\n' "$packages" | grep -v -x -F "${module}/internal/fetch/${name}" || true)" ;;
		esac
	done
	;;
esac

case "$side" in
allocator)
	selected="$(printf '%s\n' "$packages" | grep -E "$allocator" || true)"
	;;
exporter)
	selected="$(printf '%s\n' "$packages" | grep -v -E -e "$allocator" -e "$repository" || true)"
	;;
exporter-core)
	selected="$(printf '%s\n' "$packages" | grep -E "$core" || true)"
	;;
exporter-rest)
	selected="$(printf '%s\n' "$packages" | grep -v -E -e "$allocator" -e "$repository" -e "$core" || true)"
	;;
discovery-rules)
	# A package's tests are listed by go list -test as the package, its
	# test variant "<path> [<path>.test]", its external tests
	# "<path>_test [<path>.test]" and its test binary "<path>.test"; each
	# is put back to its package's path.
	rules="${module}/internal/discovery/rules"
	selected="$(go list -tags "$tags" -test -f '{{.ImportPath}} {{join .Deps " "}}' ./... |
		awk -v rules="$rules" '{ for (i = 1; i <= NF; i++) if ($i == rules) { print $1; next } }' |
		sed -e 's/\.test$//' -e 's/_test$//' | sort -u | grep -v -E "$repository" || true)"
	;;
*)
	echo "ci-packages: the side must be allocator, exporter, exporter-core, exporter-rest or discovery-rules, not \"${side}\"" >&2
	exit 2
	;;
esac

# A directory whose name begins with zz_ is a throwaway folder in a
# checkout, as .gitignore has it, and no side's.
selected="$(printf '%s\n' "$selected" | grep -v -E "^${module}/(.*/)?zz_" || true)"

if [ -z "$selected" ]; then
	echo "ci-packages: no package is on the ${side} side" >&2
	exit 1
fi
printf '%s\n' "$selected"
