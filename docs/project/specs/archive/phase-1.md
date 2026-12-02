# SPEC-PHASE1 — Terratest Seamless Integration (Roadmap Phase 1)

> Historical delivered-phase contract. Paths and environment notes are
> preserved for traceability; current locations are defined in
> [Repository layout and ownership](../../repository-layout.md).

Single source of truth for Phase 1. Implements docs/project/specs/core.md unchanged; this file ADDS
contracts. Module `nimbus`, Go 1.22, stdlib-only where possible — **no new
third-party dependencies in go.mod** (terratest sample tests in docs may show
Terratest usage but our code must not import gruntwork-io/terratest).

Core enabler already landed on main (commit cd4c5fe):
`internal/app` — `app.New(app.Options{Gateway, DB, Logger}) (*App, error)`,
`App.Serve()`, `App.ListenAndServe(net.Listener)`, `App.Shutdown(ctx)`,
`App.Store()`, `App.Addr()`, `App.Config()`. `gateway.Server.Serve(l net.Listener)`
exists for ephemeral ports. `cmd/server` is a thin wrapper.

---

## 1. `terratest/` package (branch `terratest`) — package name `nimbustest`

Root-level dir `terratest/`, importable as `nimbus/terratest`. Purpose: one-line
drop-in for Terratest/Go tests targeting Nimbus instead of real cloud.

### Public API (exact signatures)

```go
package nimbustest

type Instance struct { /* unexported */ }

type Option func(*config)

func WithFixtureFile(path string) Option      // seed state from a .tfstate JSON file
func WithFixture(r io.Reader) Option          // seed from tfstate JSON stream
func WithRegion(region string) Option         // default region (default "us-east-1")
func WithJUnit(path string) Option            // auto-write JUnit XML at cleanup
func WithKeepState() Option                   // don't delete temp dir (debugging)

// New starts an ephemeral in-process Nimbus (127.0.0.1:0, temp-dir SQLite),
// registers t.Cleanup for shutdown+teardown, fails the test on error.
func New(t testing.TB, opts ...Option) *Instance

func (i *Instance) Endpoint() string        // "http://127.0.0.1:PORT"
func (i *Instance) AWSEndpoint() string     // Endpoint() + "/aws/"
func (i *Instance) AzureEndpoint() string   // Endpoint() + "/azure/"
func (i *Instance) GCPEndpoint() string     // Endpoint() + "/gcp/"
func (i *Instance) Region() string
func (i *Instance) StateDir() string        // temp dir holding the SQLite file

// Env returns the environment a CLI tool / SDK needs to target this instance:
//   NIMBUS_ENDPOINT, AWS_ENDPOINT_URL (=> AWSEndpoint()), AWS_REGION,
//   AWS_ACCESS_KEY_ID="nimbus", AWS_SECRET_ACCESS_KEY="nimbus",
//   AZURE_ENDPOINT (=> AzureEndpoint()), GCP_ENDPOINT (=> GCPEndpoint())
func (i *Instance) Env() map[string]string
func (i *Instance) SetEnv(t testing.TB)     // t.Setenv for every Env() entry

// Snapshot/Restore: full state round-trip (SQLite backup via VACUUM INTO or
// file copy while instance is quiesced; stdlib only).
func (i *Instance) Snapshot(t testing.TB) []byte
func (i *Instance) Restore(t testing.TB, snap []byte)

// Requests returns the request-inspector log for this instance
// (GET /api/v1/requests), for evidence/assertions.
type RequestRecord struct {
    Method, Path, Provider, Service string
    Status                          int
    At                              time.Time
}
func (i *Instance) Requests(t testing.TB) []RequestRecord

// WriteJUnit writes a JUnit XML report: one <testsuite name="nimbus-<id>">,
// one <testcase> per tracked test/subtest (name, classname, time, optional
// <failure>), <system-out> containing the request log summary. Record results
// via RecordResult (auto-called for the owning test in New's cleanup).
func (i *Instance) RecordResult(name string, d time.Duration, err error)
func (i *Instance) WriteJUnit(t testing.TB, path string)
```

### Fixture seeding
Reuse the existing terraform import API (`internal/terraform`, see its routes —
POST tfstate JSON). `WithFixture*` posts the tfstate after boot and fails the
test on non-2xx.

### Files
- `terratest/instance.go` (New/Option/lifecycle), `terratest/env.go`,
  `terratest/snapshot.go`, `terratest/junit.go`, `terratest/requests.go`
- `terratest/instance_test.go` — covers: boot+health, isolation (2 instances,
  create bucket in A, absent in B), snapshot/restore round-trip, fixture seeding
  from a small hand-written tfstate, JUnit output validates as XML with correct
  counts, Env()/SetEnv contents.
- `terratest/example_test.go` — godoc-style `Example` showing the Terratest
  usage pattern (env override + terraform options), compile-checked.
- `terratest/INTEGRATION.md` — what it touches, how to extend.

### Rules
- Instance boot: `net.Listen("tcp","127.0.0.1:0")` → `app.New` with
  `db.Config{SQLitePath: <tmpdir>/nimbus.db}` → `go app.ListenAndServe(l)` →
  poll `/api/v1/health` until 200 (5s timeout).
- Cleanup order: Shutdown (5s ctx) → remove temp dir unless WithKeepState.
- Parallel-safe: every instance is fully independent (own port, own DB); no
  globals. Document: "namespace = instance".
- No edits outside `terratest/` except none allowed. If you believe a core
  change is needed, stop and report instead.

## 2. `cmd/nimbus` CLI (branch `cli`)

New binary `cmd/nimbus` (separate from cmd/server). In-process server via
`internal/app` — no docker, no subprocess server.

```
nimbus test [--junit PATH] [--keep] [--timeout DUR] [--workdir DIR] [-- CMD...]
nimbus reap [--older-than DUR] [--dry-run]
nimbus version
```

### `nimbus test`
1. Create ephemeral workdir: `$TMPDIR/nimbus-test-<timestamp>-<rand>/` with
   `meta.json` {pid, started_at, endpoint}.
2. Boot in-process Nimbus on 127.0.0.1:0, SQLite in workdir.
3. Run CMD (default: `go test ./...`) as subprocess with env = os.Environ +
   NIMBUS_ENDPOINT, AWS_ENDPOINT_URL, AWS_REGION, AWS_ACCESS_KEY_ID=nimbus,
   AWS_SECRET_ACCESS_KEY=nimbus, AZURE_ENDPOINT, GCP_ENDPOINT, NIMBUS_STATE_DIR.
   Wire stdin/stdout/stderr through.
4. On exit: shutdown server; unless --keep, delete workdir; propagate child
   exit code. On SIGINT/SIGTERM: kill child, cleanup, exit 130.
5. `--junit PATH`: after the run, fetch `/api/v1/requests` and write a JUnit
   XML file: testsuite "nimbus-run", one testcase per request
   (name = "METHOD path", failure when status >= 400), so CI gets evidence
   even for non-Go test commands.
6. `--timeout` (default 30m): kill child on expiry, exit 124.

### `nimbus reap`
Scan `$TMPDIR` for `nimbus-test-*` dirs; delete those older than `--older-than`
(default 1h) whose pid is dead; `--dry-run` lists only. This is the reaper for
state leaked by force-killed runs.

### Files
`cmd/nimbus/main.go` (+ subcommand files as you see fit), `cmd/nimbus/main_test.go`
(end-to-end: `nimbus test -- go run <tiny probe>` or a shell snippet that curls
$AWS_ENDPOINT_URL health; reaper test with fake meta.json), `cmd/nimbus/INTEGRATION.md`.
Version: constant `0.2.0-phase1`.

## 3. CI templates + conformance suite (branch `ci`)

### CI templates — `examples/ci/`
Copy-paste-ready, each: build nimbus, run a Go test suite against it, upload
JUnit artifact. Comments explaining each step.
- `examples/ci/github-actions.yml` — workflow: setup-go, `go build ./cmd/nimbus`,
  `nimbus test --junit junit.xml -- go test ./... -v`, `actions/upload-artifact`
  + `dorny/test-reporter`-style JUnit publish step (keep it generic/commented).
- `examples/ci/gitlab-ci.yml` — test job with `artifacts:reports:junit`.
- `examples/ci/Jenkinsfile` — declarative pipeline, `junit` step.
- `examples/ci/README.md` — how to adapt each.

### Conformance suite v1 — `tests/conformance/`
`go test ./tests/conformance/...` boots ONE ephemeral instance via internal/app and
runs a smoke matrix across **all 28 services** (14 AWS + 7 Azure + 7 GCP —
count from internal/{aws,azure,gcp} registrations):
- One `TestConformance/<provider>/<service>` subtest per service doing the
  canonical create→get/list→delete (or closest supported op) via raw HTTP.
- Stdlib only. Skip (not fail) with reason when an op needs Docker.
- After the run, `TestMain`/teardown writes `tests/conformance/report.json`
  (machine-readable: per service {ops passed/failed/skipped}) and regenerates
  the score table in `docs/conformance.md` between `<!-- BEGIN CONFORMANCE -->`
  markers.
- Files: `tests/conformance/conformance_test.go`, `tests/conformance/report.go`,
  `tests/conformance/INTEGRATION.md`.

### Docs
- `docs/testing.md` — the Terratest integration guide: before/after code
  sample (real AWS vs Nimbus via nimbustest.SetEnv / provider endpoints
  override snippet for hashicorp/aws, azurerm, google providers), `nimbus test`
  usage, CI template links, JUnit evidence, snapshot/fixtures, troubleshooting.
- `docs/conformance.md` — score page with markers + explanation.
- Author canonical pages in `docs/`. The independent public site imports
  them directly at build time; no `alldocs` or `docs-content` mirrors are
  maintained. Update `apps/site/src/docPages.js` when the page set changes.

## Environment notes (ALL agents)
- Go is NOT preinstalled reliably: run `bash /mnt/agents/output/scripts/ensure-go.sh`
  first each session, then `export PATH="$HOME/.local/bin:$PATH"`.
- GOPROXY is preconfigured by ensure-go.sh (proxy.golang.org is blocked).
- Shared repo: /mnt/agents/output/app (never edit directly). Worktree:
  `git -C /mnt/agents/output/app worktree add /mnt/agents/output/worktrees/<branch> -b <branch>`
  then work there. Commit on your branch; the orchestrator merges.
- Never run `git worktree prune`. Build with `go build ./...`, run `go test ./...`
  before committing. gofmt clean.
