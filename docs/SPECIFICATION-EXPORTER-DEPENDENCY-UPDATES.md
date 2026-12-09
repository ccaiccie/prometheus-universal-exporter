# Exporter Specification — Dependency Updates

This is a part of the [exporter specification](SPECIFICATION-EXPORTER.md),
which lists its parts and keeps its section numbers.

---

## 42.16 Automated dependency updates

Dependency updates MUST be proposed automatically and MUST never be applied
automatically: every update arrives as a pull request a maintainer merges.

The Go modules and the GitHub Actions used by the workflows, and by the
repository's own actions under `.github/actions/`, MUST be updated by
Dependabot, configured in `.github/dependabot.yml`. The minor and patch updates
of each MUST be grouped into a single pull request, because these move together
and reviewing one green build is better than triaging one pull request per
module. The Go modules' major version updates MUST be excluded, by an `ignore`
of `version-update:semver-major` for every module: a Go major version lives at
a different import path and needs code changes, so it is deliberate work rather
than an automated proposal. The GitHub Actions' major version updates MUST be
proposed, in a group of their own apart from the minor and patch one: every
action is pinned to a commit SHA, so a new major runs only once its pull
request is merged, and in a pull request of its own it is reviewed by itself
and holds up no minor or patch update. Tests MUST keep the Go modules' ignore
and the Actions' two groups by reading the configuration.

The Python modules that only the tests use — `prometheus-client`, for its
strict OpenMetrics parser — are no part of the image and MUST be pinned, each
to one version, in `test/python/requirements.txt`, and updated by Dependabot's
`pip` updates of that directory, which MUST stay within each module's major
version by the same `ignore` as the Go modules': a new major of the parser can
read the exposition formats differently, which the suite's verdicts rest on.
Every workflow that runs the test suite MUST
install that file before the suite and MUST run the suite with
`STRICT_OPENMETRICS_PARSER` set, and the tests that give answers to that
parser MUST then fail, with the message they are otherwise skipped with, where
`python3` or the module is missing: a run of a workflow MUST NOT pass with
those tests left out. Without the variable they MUST be skipped there, so the
suite runs on a machine without the module. CI MUST run the Go suite when that
file changes. Tests MUST enforce the install step, the variable and the
Dependabot entry by reading the workflows and the configuration.

The versions pinned in the Dockerfile MUST be updated by a scheduled workflow
rather than by Dependabot. They are declared as build arguments and interpolated
into the `FROM` lines and the `pip install`, which the Docker ecosystem updater
cannot resolve; a configuration that appears to cover them would silently
propose nothing.

The resolver MUST live in the repository as ordinary Go code under `tools/`, so
its rules are covered by the same test suite as the exporter, and MUST:

- never cross a major version, for any pin;
- never move `PYTHON_VERSION` to another Python feature release (its second
  component, `3.12` to `3.13`): collector scripts run on that interpreter, a
  feature release removes standard-library modules and changes behaviour, and
  the suite cannot cover scripts it does not have. A `PYTHON_VERSION` pinned to
  a patch release MAY move within its feature release. Go's version and the
  Python libraries MUST keep moving by minor and patch versions;
- when a newer Python feature release is published in the image form the build
  pulls, say so in the pull request summary, naming the release, the one
  `PYTHON_VERSION` stays at, and that it moves by hand only (`Python 3.14 is
  available; PYTHON_VERSION stays at 3.12 until it is bumped by hand, because
  collector scripts run on it`), and in the run's output. That line MUST appear
  only in a summary written for other updates: a newer Python alone MUST NOT
  write a summary or change the Dockerfile, so it opens no pull request;
- keep each pin's granularity, so a two-component pin such as `1.27` is only
  ever replaced by another two-component version. A two-component image tag is a
  floating tag that already picks up patch rebuilds, so rewriting it to
  `1.27.4` would freeze it and make the pin worse rather than better;
- reject pre-release, release-candidate and development versions, and accept
  PEP 440 post-releases, which one of the pinned Python packages uses;
- draw image candidates from the exact tag form the build pulls, so a proposed
  version is known to exist as `golang:<version>-alpine` rather than merely to
  have been released upstream;
- ignore PyPI releases whose files have all been yanked, which pip will not
  install; and
- fail rather than silently propose nothing when a source cannot be reached, or
  when the build argument it is asked to rewrite is missing or declared more
  than once.

The pin table and the Dockerfile MUST be kept in agreement by a test, so a
renamed or removed build argument cannot leave a dependency unwatched.

The workflows MUST build, test, lint and check for vulnerabilities with the Go
version the Dockerfile pins, resolved to that minor's newest patch release, so
CI tests the Go that ships, a release's archives and image carry the same Go,
and a new Go release arrives through the dependency update, tested before it
is proposed, rather than breaking the default branch between two unchanged
commits. Only the dependency update's resolver MAY use the current stable Go.
A workflow MUST NOT install Go from the `go` directive (`go-version-file`), since that installs exactly the minimum the
module declares, which may be a patch release missing security fixes. The pinned golangci-lint version MUST be a release that
supports that Go: golangci-lint type-checks with the `golang.org/x/tools` it was
released with, which cannot read the standard library of a newer toolchain or a
newer export data format (Go 1.27.2's against v2.13.2) and fails rather than
reporting a lint finding. The linter version MUST be pinned
identically in the Makefile and in CI, and a test MUST keep the two in step, so
that a clean local `make lint` continues to mean a clean CI run. The `go` directive in `go.mod` MUST remain the minimum the
module requires — it is raised by dependency updates, not by the toolchain the
build happens to use — and the Dockerfile MUST pin a Go version that satisfies
it.

`make helm-test` MUST make every chart check the CI workflow makes — the same
renders, the same values that must be rejected, the same lines looked for in
what is rendered — and no other, and a test MUST compare the two, so that a
clean local run means a clean CI run and the reverse. `make helm-test` MUST
refuse any helm but the pinned release, reading a version without a patch,
the release line a helm built from source reports (`v4.3`), as its `.0`
release (`v4.3.0`) and comparing any other whole, and `make helm-install`
MUST install one it accepts: built from source with `go install`, helm
reports only its release line (`v4.3`) unless the version is set at link time
as helm's own release build sets it
(`-X helm.sh/helm/v4/internal/version.version`), so the target MUST pass that
flag with the pinned version.

`make ci` MUST run every go command the CI workflow's jobs run, beside
the `go mod download` that fills their module cache, and reach every make
target the jobs run other than the installing ones, so that a clean local
`make ci` means a clean CI run; every target of the Makefile MUST be
`.PHONY`, since none makes a file of its name. A test MUST check both.

Every workflow step that runs `go mod download` MUST try it up to three
times, waiting between tries: the module proxy now and then breaks off a
download (`stream error: … INTERNAL_ERROR`), which would otherwise fail a job
for nothing the change did. A test MUST check every such step of the
workflows, a step of an action of the repository's own read as a step of
each job that uses it.

A dependency update can raise the go directive in a pull request that touches no
workflow, which leaves every later build failing with `go.mod requires go >= X`
and nothing nearby to explain it. A test MUST therefore verify that every Go
version a workflow requests, and the version the Dockerfile pins, satisfies the
go directive; the current stable release, which the resolver requests,
satisfies it by definition.

The scheduled workflow MUST run the resolver, and when anything moved MUST run
the full quality suite and build the container image against the new versions
before opening a pull request. A proposed version that does not build or breaks
a test MUST fail the workflow rather than arrive as a pull request that looks
ready to merge.

The workflow opens the pull request with the repository's `GITHUB_TOKEN`. The
documentation MUST say which repository setting that needs ("Allow GitHub
Actions to create and approve pull requests", without which the run fails at
its last step after pushing the `deps/dockerfile` branch), and that a pull
request opened with that token does not start `ci.yml`, so the suite the
update workflow ran is the proposal's test until the pull request is closed
and reopened.

Both schedules MUST land during Bulgarian working hours on a working day.
Dependabot MUST use an explicit `Europe/Sofia` timezone so the run does not
drift when daylight saving changes. The workflow's cron is evaluated in UTC,
which has no daylight saving, so its hour MUST be chosen to fall mid-morning in
Sofia in both halves of the year.
