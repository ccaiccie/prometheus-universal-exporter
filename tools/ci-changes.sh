#!/bin/sh
# Sets the outputs every job of ci.yml runs its steps under, from those of
# the job's changed-path filter (.github/ci-filters.yml). paths-filter
# compares a tag push with the tag's merge base on main, which for a tag on
# main's newest commit is that commit: no file has changed, every step would
# be skipped and the run pass, and the release workflows would take it for
# CI passing on the commit (tools/ci-passed.py). So on a tag push every
# output is true, and otherwise it is the filter's own.
#
# Env: REF_TYPE, github.ref_type; CHANGED, the filter's changes output, a
# JSON list of the names of the outputs that matched; OUTPUTS, every output
# of the filter, which a test keeps so; GITHUB_OUTPUT, where they are set.
set -eu
for output in $OUTPUTS; do
	value=false
	if [ "$REF_TYPE" = tag ] || printf '%s' "$CHANGED" | grep -q "\"$output\""; then
		value=true
	fi
	echo "$output=$value" >>"$GITHUB_OUTPUT"
done
