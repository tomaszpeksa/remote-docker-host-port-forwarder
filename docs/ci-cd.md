# CI/CD Pipeline Documentation

This document describes the continuous integration and continuous delivery (CI/CD) infrastructure for the Remote Docker Host Port Forwarder project.

## Overview

The project uses GitHub Actions for automated testing, code quality checks, and releases. The CI/CD pipeline ensures code quality, catches bugs early, and streamlines the release process.

## Workflows

### 1. CI Workflow (`.github/workflows/ci.yml`)

**Triggers**: Push to `main`, Pull Requests

The primary continuous integration workflow that runs on every code change.

**Jobs**:

- **lint**: Code quality checks
  - `go vet` - Static analysis
  - `gofmt -s` - Code formatting
  - `golangci-lint` - Comprehensive linting

- **test**: Infrastructure-independent tests
  - Runs on pinned Go 1.27.4 with race detection and uncached execution
  - Clears integration host/key variables; remote scenarios self-skip
  - Instruments production packages (`cmd/...`, `internal/...`) for coverage
  - Retains JSON results, stderr, exits, inventory and coverage even after failure

Real SSH/Docker scenarios run in the separate Integration Tests workflow.

- **build**: Verify build
  - Builds for `linux/amd64`
  - Uploads binary artifact

**Duration**: ~5 minutes

### 2. Release Workflow (`.github/workflows/release.yml`)

**Triggers**: Git tags matching `v*` (e.g., `v1.0.0`)

Automatically builds and publishes releases when a version tag is pushed.

**Jobs**:

- **goreleaser**: Automated release with GoReleaser
  - Builds for all target platforms
  - Creates compressed archives (tar.gz/zip)
  - Generates SHA256 checksums
  - Creates GitHub Release with notes

- **build-manual**: Fallback manual build
  - Matrix builds for multiple OS/arch combinations
  - Platforms: linux, darwin, windows
  - Architectures: amd64, arm64

**Output**: GitHub Release with binaries for all platforms

### 3. Code Quality Workflow (`.github/workflows/quality.yml`)

**Triggers**: Push to `main`, pull requests targeting `main`, manual dispatch

Advanced code quality and security checks.

**Jobs**:

- **security**: Security scanning
  - All gosec rules/SSA through the pinned official golangci-lint release; hosted config preserves medium/medium thresholds (local Make uses low/low)
  - Native golangci JSON, stderr, scanner exit, selected config and package scope; incomplete analysis fails
  - Attempts report upload even if scanning fails; scanner failure remains a failure

- **coverage**: Test coverage analysis
  - Generates HTML coverage report
  - Calculates coverage percentage
  - (Optional) Uploads to Codecov
  - Comments coverage on PRs

- **dependencies**: Dependency checks
  - Checks for outdated dependencies
  - Runs `govulncheck` for vulnerabilities
  - Verifies `go.mod` is tidy

### 4. Documentation Workflow (`.github/workflows/docs.yml`)

**Triggers**: Push to `main`, PRs affecting `docs/` or `*.md` files

Ensures documentation quality and validity.

**Jobs**:

- **markdown-lint**: Markdown style checking
- **link-check**: Validates all links in docs
- **spell-check**: Spell checking (informational)
- **validate-structure**: Checks required files exist

### 5. Integration Test Workflow (`.github/workflows/integration-test.yml`)

**Triggers**: Matching Go/module/workflow changes in pull requests targeting `main`,
manual dispatch, nightly schedule (2 AM UTC).

The `integration-test` job starts an SSH container on the isolated hosted runner,
mounts its Docker socket, and runs SSH, stream, one-port, full-suite and private
command trust phases. The fixture bootstrap pins image digests/package revisions,
uses fresh container-owned host keys, trusts only its public key obtained through
the retained container, and restores disposable-account configuration exactly.
Private keys/config backups are never uploaded. Native build/APK/runtime/API
provenance accompanies the public test evidence.

`.github/required-trust-tests.txt` names every mandatory trust subcase. The workflow
requires actual PASS records across full-suite/internal-package JSON, in addition
to both recovery guards. Native askpass positive controls must fire with
BatchMode=no; application refusal must complete before deadlines without prompting.
The conditional control-check test mixes an owned fake-child association with a
real OpenSSH command; only separate Master/HTTP scenarios establish real lifecycle
and recovery behavior. Local/preconfigured-host runs do not execute this disruptive
hosted matrix. Missing evidence or skips cannot satisfy these mandatory scenarios.

The production launch inventory is explicit (all invoke SSH with BatchMode=yes):

| Source | Actual launch methods |
| --- | --- |
| `internal/ssh/master.go` | `openConnection`, `checkConnection` |
| `internal/docker/events.go` | `EventReader.stream` (owned by `Stream`) |
| `internal/docker/inspect.go` | `InspectPorts`, `inspectPortsFromLabels` |
| `internal/manager/manager.go` | `listRunning`, `hasTestInfrastructureLabel`, `validateDockerConnectivity`, `remoteDockerPingRunner.Ping` |

The nine launch sites have actual argv and individual native BatchMode-removal
controls. `AddForward` and `CancelForward` instead use the gate-scoped, peer-verified
mux connection; they do not launch helper SSH. Their unready-connection scenarios
retain error/NotDispatched, context and NoPrompt assertions, plus a private
invocation observer installed only after the native positive prompt control. Two
counterfactual controls actually launch and join helper SSH while retaining
BatchMode and forwarding suppression; the invocation-absence assertions must fail.
A generic AST launch guard is deferred; this inventory is not a guarantee
about arbitrary future launch sites. The ping cases also require a real event on
the application's remote stream and no residual ping container, despite hostile
local Docker endpoint settings. The unchanged production `alpine:latest` ping
image is warmed on the owned daemon after the mandatory watchdog cold-miss phase,
and its actual digest is recorded separately from the pinned fixture images. Normal real inspection and label fallback cover
full IDs, short IDs and names with Docker options before `--`.

Actual-method shell regressions execute both remote shell layers using owned fake
SSH/Docker executables and real `/bin/sh`. Container operands and enclosing scripts
are independently quoted; NUL is refused before launch. Marker-only mutations
prove both boundaries are sensitive. This does not impose a strict hex-ID policy
or repair separate malformed-event/short-ID display behavior.

A separate bounded diagnostic step retains all fourteen controls: three historical
policy overlays, nine individual BatchMode removals and two no-helper controls.
The policy overlays derive only `StrictHostKeyChecking=accept-new` and
`UserKnownHostsFile=/dev/null` from the verified immutable accepted-A Master, then
inject those options into the current `Master.openConnection`. They preserve its
current interfaces, lifecycle, authentication and forwarding suppression; this is
not historical whole-file execution or optional test-key injection.

These are not frozen-candidate passes: each must execute and fail its named
scenario for the expected reason, not a compile/load error, skip or deadline kill.
Every row snapshots candidate bytes/mode, records its actual diff/hash and pipeline
statuses, restores and verifies source/index state, then requires the selected
restored scenario to pass. The EXIT receipt records restoration even after failure
and never replaces the primary error with cleanup success. Local unit tests run
the actual script with isolated command boundaries, including invalid evidence and
restoration failures; they do not substitute for the hosted SSH counterfactuals.
Cleanup results are retained alongside the scenario artifacts, without private keys
or account configuration backups. The
same disposable runner also exercises the documented Make fixture lifecycle:
up, a named Manager test in its per-invocation runtime HOME, down, a second up,
both real stability cases, and down. Named PASS guards reject skips; uncertain
publisher failure retains runtime storage rather than deleting its lock inode.

The additive owned-isolation phase builds the actual CLI and records its binary
hash/build information. Three contender processes (same target, different fixture
alias, and directory alias) must exit before their marker-only SSH can dispatch;
the incumbent and its successor must serve fresh exact-body HTTP through real SSH.
Separate native processes also own production Masters with disjoint forwards:
retiring one must preserve the other's socket and HTTP traffic. Runtime directories
are removed only after owned processes join; uncertain cleanup retains them.

`.github/required-isolation-tests.txt` and `scripts/check-isolation-evidence.sh`
require exact package/name RUN-to-PASS records and completed packages. Guard tests
exercise missing, skipped, wrong-name/package, malformed and unfinished evidence.
Source controls disable admission or the final-writer join, or lengthen the private
mux pathname; only named behavioral assertion failures followed by exact-source
restoration and green count. These diagnostic binaries/results are distinct from
the unchanged candidate. Inherited scenarios and stability deadlines are unchanged;
the five-minute isolation and eight-minute control phases share the 100-minute
job ceiling with watchdog, finite-stream and inherited proof. Both
isolation phases run after the mandatory cold-miss proof and image warm-up.

Native Linux/macOS tests bind both the actual generated private socket address and
its reserved OpenSSH dot-plus-16-character temporary address. This proves the
kernel pathname budget on the executing OS, not authenticated macOS SSH behavior
or arbitrary-long-HOME status sockets. The constructor's byte budget includes NUL
against Darwin's 104-byte `sun_path`; Linux supplies 108 bytes. The temporary-name
basis is OpenSSH portable `mux.c`, `muxserver_listen` (for example tag `V_10_3_P1`),
which appends the random suffix before binding and linking the final address.
Actual authenticated SSH/HTTP scenarios run only on the owned Linux fixture.

It does not run a nested Docker daemon or a separate remote-host job. The legacy
manual `ssh_host` input does not change the fixed localhost harness.

### Reading test evidence

Coverage measures production packages, not only external test packages; there is
no percentage gate. Coverage is not proof of traffic, recovery or a skipped scenario.
Each CI artifact includes raw Go JSON, stderr, process exits, a listing and an
inventory. Integration profiles/results are separate per phase; do not add repeated
phase executions as if they were unique tests.

- `results`: actual pass/fail/self-skip events, with top-level/subtest labels and skip output.
- `excluded`: listed top-level tests deliberately omitted by the phase selector.
- `unrun`: selected listed tests with no start event, including phases blocked by earlier failure.
- `unfinished`: tests that started but have no completion event.
- `process_exit`: Go/tee exits, or `unrun` when the command never ran.

Listing is not execution. Dynamic subtests cannot be enumerated beforehand;
missing listing/artifact data is a limit, not a pass. Empty execution files represent
no observed tests. Unit checks intentionally leave real-host scenarios self-skipped.
The one-port test separately waits for its owned nginx backend before asserting
forwarded traffic; successful preflight or local TCP acceptance alone is insufficient.

## Local Development

### Using the Makefile

The project includes a comprehensive Makefile for local development:

```bash
# Show all available targets
make help

# Build for current platform
make build

# Run unit tests
make test

# Run integration tests (requires SSH_TEST_HOST)
make test-integration

# Run linters
make lint

# Format code
make fmt

# Generate coverage report
make coverage

# Build for all platforms
make release

# Install to GOPATH/bin
make install

# Run all checks (lint + test)
make check

# Full CI pipeline locally
make ci

# Check development environment
make doctor
```

### Environment Variables

For integration tests:

```bash
# Explicitly request tests against an isolated, configured SSH/Docker host
export SSH_TEST_HOST=ssh://your-username@your-ssh-host:22

# Optional fixture-command identity only; the application ignores this variable.
# Configure OpenSSH IdentityFile (or an agent) for application authentication.
export SSH_TEST_KEY_PATH=/path/to/test-key
```

### Pre-commit Hooks

The project supports pre-commit hooks to catch issues before committing:

**Installation**: install the optional hook/documentation sets from
[CONTRIBUTING](../CONTRIBUTING.md#installing-development-tools), then:

```bash
mise exec -- pre-commit run --all-files
mise exec -- pre-commit install
```

The first hook rejects missing or ambient tool providers before any Go/Markdown
hook runs. Hook registration is explicit and optional. The manual
`scripts/pre-commit.sh` entrypoint still operates on staged Go files and checks
its required providers before running them.

**What the hooks check**:
- Code formatting (gofmt)
- Static analysis (go vet)
- Fast unit tests
- No hardcoded credentials
- No debug statements (warning only)

All local Make/Go examples assume the base tool set is installed and commands
are run through `mise exec --` or an activated mise shell.

## Running Tests Locally

### Unit Tests

```bash
# All unit tests
make test

# Specific package
go test ./internal/ssh/...

# With coverage
make coverage

# Verbose output
make test VERBOSE=1
```

### Integration Tests

```bash
# Use the configured isolated host (required by this make target)
export SSH_TEST_HOST=ssh://testuser@localhost:2222
make test-integration

# Direct with go test; a configured but unavailable host fails preflight
go test -v -count=1 -timeout=15m ./tests/integration/...

# Single test; package selection alone does not request infrastructure
go test -v -count=1 -timeout=3m -run '^TestManager_ContainerWithOnePort$' ./tests/integration/
```

### Benchmarks

```bash
# Run benchmarks
go test -bench=. -benchmem ./...

# Specific benchmark
go test -bench=BenchmarkReconcile ./internal/reconcile/
```

## Release Process

### Creating a Release

1. **Update CHANGELOG.md**:
   ```markdown
   ## [1.0.0] - 2024-01-15

   ### Added
   - New feature

   ### Fixed
   - Bug fix
   ```

2. **Create and push tag**:
   ```bash
   git tag -a v1.0.0 -m "Release v1.0.0"
   git push origin v1.0.0
   ```

3. **Automated steps**:
   - GitHub Actions builds all platform binaries
   - Creates GitHub Release
   - Attaches binaries and checksums
   - Publishes release notes

### Version Numbering

Follow [Semantic Versioning](https://semver.org/):

- **MAJOR** (v2.0.0): Breaking changes
- **MINOR** (v1.1.0): New features, backward compatible
- **PATCH** (v1.0.1): Bug fixes, backward compatible

Pre-release versions:
- `v1.0.0-rc.1` - Release candidate
- `v1.0.0-beta.1` - Beta version
- `v1.0.0-alpha.1` - Alpha version

## Adding New Workflows

To add a new workflow:

1. Create `.github/workflows/your-workflow.yml`
2. Define trigger conditions
3. Add jobs and steps
4. Test with `workflow_dispatch` trigger
5. Update this documentation

Use the existing CI workflow as the bootstrap example: SHA-pinned mise-action,
exact bootstrap checksum, automatic install/environment/PATH export and caching
disabled, then named project-scoped locked installs plus provider checks. Run
existing commands through `mise exec --`; keep Make/scripts as logic owners.
Actions and hook revisions remain in their native files, not in mise tasks.

## Troubleshooting

### CI Failures

**Lint failures**:
```bash
# Fix formatting locally
make fmt

# Run linters
make lint
```

**Test failures**:
```bash
# Run specific failing test
go test -v -run TestName ./path/to/package

# With race detector
go test -race ./...
```

**Integration test failures**:
- Check SSH_TEST_HOST is accessible
- Verify Docker is running
- Check network connectivity
- Review workflow logs for specific errors

### Build Failures

**GoReleaser issues**:
```bash
# Test release locally
mise exec -- goreleaser release --snapshot --clean --skip=publish

# Validate configuration
mise exec -- goreleaser check
```

**Platform-specific build issues**:
```bash
# Build for specific platform
GOOS=linux GOARCH=amd64 go build ./cmd/rdhpf
```

## Performance Optimization

### Caching

Managed CI tools use isolated runner-temporary config/data/cache directories.
Mise action caching is deliberately disabled during locked adoption; installs
verify the selected artifacts. This does not claim installed caches are
continuously byte-reverified. `GOTOOLCHAIN=local` prevents automatic compiler
substitution. No token persistence or additional workflow permissions are added.

### Parallel Execution

- Jobs share the pinned Go version; independent lint/test/build jobs run concurrently
- Lint and test jobs run concurrently
- Build matrix parallelizes cross-platform builds

### Fast Feedback

- Fail fast: Stops on first failure
- Unit tests complete in <1 minute
- Full CI pipeline in ~5 minutes

## Badges

Add these badges to README.md:

```markdown
[![CI](https://github.com/your-org/rdhpf/actions/workflows/ci.yml/badge.svg)](https://github.com/your-org/rdhpf/actions/workflows/ci.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/your-org/rdhpf)](https://goreportcard.com/report/github.com/your-org/rdhpf)
[![codecov](https://codecov.io/gh/your-org/rdhpf/branch/main/graph/badge.svg)](https://codecov.io/gh/your-org/rdhpf)
[![License](https://img.shields.io/github/license/your-org/rdhpf)](LICENSE)
```

## Security

### Secrets Management

Required secrets (configure in repository settings):

- `CODECOV_TOKEN` - (Optional) For coverage uploads
- `SSH_TEST_PRIVATE_KEY` - (Optional) For remote integration tests
- `SSH_TEST_USER` - (Optional) For remote integration tests

Never commit:
- API keys
- Passwords
- SSH private keys
- Access tokens

The pre-commit hooks check for hardcoded credentials.

## Future Enhancements

Planned improvements:

- [ ] Docker image builds and publishing to registry
- [ ] Snap/deb/rpm package generation
- [ ] Automated dependency updates (Dependabot)
- [ ] Performance regression testing
- [ ] Canary deployments
- [ ] Multi-architecture Docker images

## Resources

- [GitHub Actions Documentation](https://docs.github.com/en/actions)
- [GoReleaser Documentation](https://goreleaser.com/)
- [Pre-commit Framework](https://pre-commit.com/)
- [Semantic Versioning](https://semver.org/)

### Mandatory discovery repair evidence

The additive `discovery-owned` phase executes actual Manager.Run, Docker
commands/parser, State and gated Diff/Apply against the same pinned owned fixture.
`.github/required-discovery-tests.txt` requires exact passes for:

- `TestManagerDiscoveryOwnedStartupGap`
- `TestManagerDiscoveryOwnedInventoryOverlap`
- `TestManagerDiscoveryOwnedDowntime`
- `TestManagerDiscoveryOwnedInspectRetry`

Gates surround real command dispatch/results, not simulated inventories or event
replay. Each case records full IDs, unique HTTP200 bodies, once-only target
transitions, stopped-listener ECONNREFUSED, history/CreatedAt and joined cleanup.
CLI/Engine/API negotiation and source/tree identities accompany the artifact.
The workflow records Go/tee exits and fails on missing/skipped names or malformed
JSON/jq errors; native unit tests execute that actual shell block negatively.

`scripts/itest-discovery-mutations.sh` records seven diagnostic source overlays:
`disable-fence`, `disable-retry`, `disable-absence`, `disable-partial-preserve`,
`disable-unapplied`, `disable-size-error`, and `advance-deferred-cursor`.
The last restores the capacity-starvation behavior and must fail a desired-merge
assertion for six individually admissible owners. Named assertion reds, exact original
bytes/hashes/diffs and restored greens distinguish these from candidate evidence.
The first three controls exercise all four owned cases; the remaining controls
exercise focused production-method tests. Compile failures, test timeouts and
unjoined cleanup are not accepted as regression reds.

All inherited 89 mandatory trust names, fourteen trust controls, S08 full-ID
control, both two-loss/monitor proofs, both full three-minute Make stability
cases and cleanup remain mandatory. Discovery adds evidence rather than replacing
those requirements. Native compilation is not owned runtime proof, nor does this
workflow imply release, cask/Gatekeeper or every-platform runtime clearance.

The owned fixture pins Alpine's indexed `docker-cli=29.9.3-r1` from the normal
stable 3.24 repository. Its
[official Alpine recipe](https://gitlab.alpinelinux.org/alpine/aports/-/blob/3.24-stable/community/docker/APKBUILD)
identifies the Docker CLI source revision. The installed client's compiler and
API versions come from the owned fixture's actual `docker version` provenance,
not inference from its package name or the application's Go toolchain. Exact
package/version assertions and normal apk signature checks remain enabled;
no package ranges, direct unindexed APK selection, mirror replacement or trust
bypass is used.

### Mandatory processing-watchdog evidence

The owned hosted workflow adds seven exact leaf PASS requirements in
`.github/required-watchdog-tests.txt`:

- `TestWatchdogOwnedColdPull`: prove an actual `alpine:latest` image miss before
  warm-up, then exercise the unchanged probe through SSH/Engine and record its
  outcome, digest when available, and exact-name cleanup. A cached image blocks
  cold proof; the test does not delete an unowned tag or silently skip.
- `TestWatchdogOwnedWarmProcessing`: retain real processing and forwarded HTTP
  for at least 130 seconds with correlated ping Engine IDs.
- `TestWatchdogOwnedStallRestart`: hold the owned stream output past one silence
  window. Require a logged stream restart that cancels the held subscription
  while an existing forward keeps serving HTTP. After release, require resumed
  processing, a forward for a container started during the silence and none for
  one stopped during it.
- `TestWatchdogOwnedCLISilentStream`: run the built shipped CLI, hold every
  owned stream's output, and require three logged restarts, the processing-based
  fatal diagnostic and exit 1 after ordinary cleanup, without user cancellation
  as the oracle. It runs the production 10-minute windows, so it takes about 40
  minutes.
- `TestWatchdogOwnedBlockedWork/Probe` and `/Inspect`: separately hold concrete
  owned real-SSH output/completion boundaries and record fatal/cancel/Wait times.
  The inspect case requires cancellation before its unchanged five-second budget;
  its separately recorded pre-dispatch probe hold prevents probe-generated health
  from shifting the horizon. A suppressed probe has no SSH child or Engine ID and
  is not real blocked-probe evidence.
- `TestWatchdogOwnedPullAllowance`: an owned real-probe completion delay exceeds
  its remaining allowance without delaying fatal initiation. This controlled
  delay is not a second cold-download claim.

The controller records application proxy, retained real-child Wait and controller
completion separately. A held output copier can delay Wait even after the remote
command exits; no claim that such a child was still executing is inferred. Native
unit tests separately prove Run cannot abandon its own watchdog/probe join. Local
joins and remote `--rm` removal are distinct facts; interrupted attempts enumerate
exact generated names/observed IDs and only verified owned leftovers are removed.

`scripts/itest-watchdog-mutations.sh` requires eight named assertion reds and
byte-exact restored greens: cancellation, probe independence, failed-handler
health, retained cause, one-time arming, remaining allowance, owner join and
inherited-output completion. Compile errors, outer timeouts, races and cleanup
leaks are not valid reds. Native guard tests execute the workflow's actual jq
predicate against missing, skipped, wrong-package/name, malformed and unfinished
records. Native unselected hosted tests self-skip and do not supply this proof.

The former 35-second log-only
`TestEventWatchdog_PingRunsAndDoesNotKillManagerWhenHealthy` and
`TestEventWatchdog_ExecutesPingLocally` scenarios are replaced by the warm and
CLI cases above. The Manager-level owned cases inject 30/60-second windows to
prove the mechanism against a real SSH and Engine; unit tests pin the production
10-second checks and 5/10-minute windows, and the CLI case runs them. Watchdog,
finite-stream, isolation and inherited phases share the 100-minute job ceiling. All 89
trust names, 14 trust controls, four discovery cases/seven controls, S08 identity
control, both two-loss HTTP/monitor scenarios and both full three-minute Make
stability cases plus cleanup remain required. A workflow's green summary alone
is not scenario, remote-cleanup or release clearance.

### Mandatory finite event-stream evidence

`stream-owned` requires both exact leaves in `.github/required-stream-tests.txt`:
`TestManagerStreamOwnedTermination/EOF` and `/Exit7`. On the same owned SSH/Engine
fixture, a one-shot finite Engine-history interval supplies actual start/stop
records through the production EventReader. Only the exact validated event
operation/destination can receive test-only `--since`/`--until` operands and an
optional exit 7 after successful Docker completion. Application trust/options
remain unchanged; no production replay policy or subscription readiness is implied.

An existing stream-opening seam holds the Run consumer while records are accepted
and the actual stream joins, then forwards that exact terminal result. Assertions
cover pending retirement before replacement, repeated paced endings, buffered
owner changes, surviving unique HTTP content, stopped-listener refusal and one
history entry with stable CreatedAt. Native tests separately hold real inspection,
exercise cancellation/forgiveness/shared backoff, transfer inherited descriptors,
and require reaped direct children, closed copier readers and watcher completion.
Local SSH/proxy Wait and controller completion are recorded separately from remote
effects and exact-owned cleanup. Synthetic results and TCP acceptance alone do
not establish this hosted proof.

`scripts/itest-stream-mutations.sh` preserves named reds and exact restored greens
for missing pacing, accepted processing/retirement, premature direct-Wait results,
inherited-copy WaitDelay and watcher joining. The direct-Wait control first waits
for a held direct child's descriptor/identity acknowledgment. Its diagnostic
production-call overlay returns early but retains the real `cmd.Wait` under the
test's independently registered cleanup owner. Cleanup releases the reaper gate,
terminates as necessary, joins both owners and requires ECHILD, even after the
named lifecycle assertion fails. The control requires matching PID entry/join/
reaping receipts; it never drops Wait or leaves cleanup to process absence.
The copier and watcher controls remain separate guarantees. A new valid control
does not reconstruct the old invalid attempt's missing cleanup receipt.
The workflow also requires the completed six-control matrix receipt: a zero
script exit without that receipt is not success. Guard tests reject missing,
partial or old five-control receipts as well as missing, skipped, wrong-package,
malformed, unfinished or failed leaf evidence. These phases
are additive: all inherited trust, discovery, watchdog, identity, recovery and
full Make stability/cleanup requirements and their timing limits remain unchanged.
