# Changelog

Changes below describe source revisions. A source commit is not a signed binary
release. Versioned plan and worker protocols are tracked separately from the CLI.

## Unreleased

## 1.4.2 — 2026-11-29

### Fixed

- Plan sizing no longer cuts the ready list before admission control sees it.
  With both active, tasks the environment would not start (for example remote
  work while the network is down) could use up every pick and block startable
  tasks queued behind them. Admission now decides task by task while sizing
  picks, so a refused task never uses up a pick or claims its paths.

## 1.4.1 — 2026-11-29

### Fixed

- An admission override, config or signal file with text after its JSON document
  is now rejected instead of being half-read. A trailing second document could
  previously turn a hold into an unrestricted override.
- The failure breaker now sees finished attempts in a fixed task order. Map
  iteration order could previously tip its rate across the threshold.
- Delivery summary, limit diagnostics and `attempt_output` read the run again
  when journal compaction replaces the files between their read of the marker and
  the decode, instead of reporting a healthy run as broken.
- `storage migrate` names the backup file that exists. The backup guide states the
  real limits (200,000 files, 256 MiB total payload).
- `SECURITY.md` covers admission control (fixed-command host probes, bounded sidecar
  reads) and the journaled checkpoint with its `state.json.bak` copy.

## 1.4.0 — 2026-11-28

### Added

- No fixed cap on graph size. Our testing covers up to 10,000 tasks per swarm,
  sustained at about 1 task per second on a local model (complete runs,
  restart, backup and restore, interactive and headless, Apple M3 Pro). That is
  what has been tested, not a limit: a larger graph runs with the same safety
  features, and the controller prints a note that its throughput, memory and
  restore time are untested. The checkpoint byte limit (512 MiB of state) still
  applies. Swarm shapes and the sizing recommendation stay at 10,000 nodes.
- Journal and snapshot checkpoint storage. A new run with more than 1,024 tasks
  is created in this format, and `irrigator storage migrate --run DIR --format
  journal` converts a smaller one (it keeps `state.json.bak`). The format is
  one-way: an older binary cannot read or mutate a converted run.
- Opt-in admission control (`--admission`, default off) that lowers how many
  pending tasks may start when the machine or a provider is under pressure
  (`irrigator quota`, `docs/admission.md`). It writes only sidecar files in the
  run directory and never gates commits, heartbeats, cancel or status.
- MCP `cancel_cell` and `stop_run` controls (`--profile execution`) and
  `assemble_delivery` and `check_delivery` for completed runs
  (`--profile delivery`), all with `--allow-control`. Using them migrates the
  run to the journal format.
- Launcher model preferences and explicit provider opt-ins.

### Changed

- Commit cost no longer grows with event history: the plan and event details
  are shared with the in-process commit cache instead of copied, and snapshot
  pre-warm and read-lock changes shorten the exclusive section. On a 10,000-task
  local-model run the average rate rose from 1.12 to 1.25 tasks/s. The rate
  still falls across a run (about 41%); that decay is reduced, not removed.


## 1.3.2 — 2026-11-25

### Fixed

- Reject overflowing review retention, retain unrecognized change-state formats,
  report partial cleanup completion and keep review queues readable when their
  storage preview fails. Document verdict handoffs use the queued absolute
  snapshot directory, including outside the repository.

- Review pruning pins real storage directories through deletion, rejects linked
  ancestors and preserves metadata when Git or snapshot evidence is inconclusive.
  Preview and apply each recompute eligibility.
- MCP lifecycle guidance distinguishes process launch from controller progress,
  uncertain work from replay-safe reconciliation, and a verdict-time head from
  the head inspected earlier. Startup root resolution is explicit.

### Changed

- MCP guidance distinguishes a saved pause request from completed draining,
  declared replay policy from observed effects, and captured quota evidence from
  live provider availability. Review discovery is shorter, event ordering and
  cursor continuation are explicit, and local CLI handoffs cover cancellation,
  review verdicts and storage cleanup.

## 1.3.1 — 2026-11-24

### Fixed

- MCP credential-container redaction and presentation limits now match the
  declared result contract, including text summaries and lower-cap error
  truncation disclosure. Numeric token-usage measurements retain their types and
  integer precision through response sanitization, schema validation and wire
  serialization. Byte limits measure valid
  UTF-8 text, including diagnostics for paths with invalid byte sequences.
- Run discovery reports unreadable checkpoint diagnostics instead of silently
  omitting non-absence filesystem failures. Unrepresentable run paths produce
  diagnostics instead of aliased selectors, and bare-name lookup stops on an
  inspection error before considering a later matching run.
- Attempt-output presentation recursively redacts complete JSON-line credential
  containers before pagination, including records mixed with ordinary log lines.
- MCP run creation and inspection both treat `.` and `..` as workspace-relative
  selectors instead of allowing creation to target a discovery root.

### Changed

- MCP parameter guidance explains run-path resolution and task identifiers across
  inspection tools. Delivery, review and event descriptions clarify selection,
  comparison and pagination behavior while preserving existing names and controls.
- MCP setup documents the four naming/control profiles and corrects stale control
  annotations. External evaluations apply to the inventory actually captured;
  these changes do not establish a new published score.

## 1.3.0 — 2026-11-24

### Added

- Read-only `inspect_review` retrieves a queued branch's pinned comparison or a
  queued document's body and comments. Branch file selection preserves exact
  renamed and type-changed paths; queue selectors round-trip without ambiguous
  branch/tag or commit interpretation.
- Opt-in `mcp --canonical-names` selects a consistent naming preview without
  advertising duplicate aliases. Inspection has 10 tools; explicitly enabling
  controls with `--allow-control` has 15. Legacy names and read-only plugin
  defaults remain unchanged.

### Changed

- MCP definitions describe operation boundaries, parameter constraints and
  structured results, with explicit behavior hints for every tool. Starting or
  resuming work remains explicitly capable of contacting paid providers.
- Bounded schema-discovery tooling captures the actual MCP wire inventory with
  deadlines and pagination checks. These contracts do not establish a new
  external tool-definition score or native-host acceptance.

## 1.2.1 — 2026-11-23

### Changed

- The stable-install quick start consistently uses the shared
  `grainulation/homebrew` tap.

### Fixed

- Managed Codex turn requests use a compatible JSON-string output schema,
  preserving bounded continuation/helper guidance and runtime admission.
- Explicit null or incorrectly typed Codex turn controls are rejected before
  result settlement, preserving uncertain-cost receipts and raw provider output.
- Continuation schemas allow runtime-assigned IDs while helpers retain required
  local IDs. Successful mock responses validate against their dispatched guidance.
- Turn and execution-profile documentation distinguishes provider wire formats
  and the control-validation and graph-admission stages.

## 1.2.0 — 2026-11-18

### Added

- Explicit role/difficulty routing into a new managed plan with `profiles route`;
  existing profile allowlists and admitted runs remain unchanged.
- Exact-attempt provider limit/reset advisories and paginated captured output,
  with source-bound cursors, redaction and separate capture-loss metadata.
- Selective-file change application with guarded undo and checks against the
  assembled files, plus a read-only delivery summary of selections, conflicts
  and recorded check outcomes.
- An offline mock benchmark with held-out correctness checks; it does not
  establish provider cost savings or model quality.

### Changed

- Homebrew installation now uses the shared `grainulation/homebrew` tap, with
  explicit migration instructions for the former source-repository tap. Formula
  promotion can check the complete published archive checksum set and records
  its frozen source identity. Stable formula promotion follows publication of
  the verified native release archives.

### Fixed

- Homebrew recipe verification resolves the registered, trusted formula by name
  and checks its path, supporting Homebrew versions that reject path loading.

## 1.1.0 — 2026-11-17

### Added

- Opt-in command sandboxing: `--sandbox-verify` isolates test/build execution via platform sandboxes (`bubblewrap` on Linux, `sandbox-exec` on macOS).
- Seed ignored files with CoW / reflink (`--seed-ignored`): speeds up worktree provisioning while preserving task isolation.
- Read-only run prefix auto-resolution: CLI subcommands and MCP server resolve short run prefixes without requiring full paths.
- Live progress streaming (`last_activity`): heartbeats and elapsed duration reported during long-running tasks.
- Coder diagnostics sidecars: captures failed command logs and error snippets in `.irrigator/diagnostics/` for post-run analysis.
- OpenTelemetry GenAI semantic attributes: standard `gen_ai.*` semantics (`gen_ai.usage.input_tokens`, `gen_ai.usage.output_tokens`, `gen_ai.response.model`) across telemetry.
- Model Context Protocol (MCP) `ToolAnnotations`: adds `readOnlyHint`, `destructiveHint`, and `idempotentHint` metadata across all tools.
- Canonical recipes & documentation alignment: recipes for monorepos, CI pipelines, and multi-agent loops; full alignment with 1.x compatibility guidelines.
- A [Homebrew tap in this repository](docs/homebrew.md), with a development source formula, private-prefix recipe acceptance, and a stable formula pinned to verified release archives.

## 1.0.0 — 2026-11-15

### Added

- A documented [1.x compatibility policy](docs/compatibility.md), with explicit
  stable interfaces and experimental exclusions, plus fixed synthetic legacy-run
  upgrade tests for provenance, migration backups, uncertainty and spending consent.


- Antigravity as a managed execution profile: `init --managed --profile agy:MODEL` and adapter kind `agy_cli`
  (structured output via `--json-schema`, tools denied by a strict session, token-only accounting; `swarm/v4`+).
- `irrigator agents` (and `doctor`) warn when an installed Claude, Codex or agy CLI stops listing a flag
  `irrigator code` passes.
- `irrigator triage RUN`: read-only explanation of uncertain and failed cells (confirmed exit, live workers, cost,
  last progress, and for `irrigator code` cells the branch, commits and uncommitted worktree changes) with one
  recommended command each. `--fix` walks through them at a terminal and runs the chosen `resolve` (including
  accepting a code cell's branch), `retry` or `cancel`. See [recovery](docs/recovery.md#triage-stuck-cells).
- `irrigator code`: run Claude Code, Codex or Antigravity (`--agent claude|codex|agy`) on a repository, one
  task per git worktree, with results as review branches; `irrigator code cleanup` removes a run's worktrees.
  It replaces the Python `examples/coder` scripts (same branch layout, outcomes, verification, retries and
  `--continue-from`). See [coding cells](docs/coding-cells.md).
- Antigravity plugin: `agy plugin install https://github.com/grainulation/irrigator` installs the skills and the
  read-only `irrigator mcp` server (root `plugin.json` with the Agent Plugins schema, `mcp_config.json`, `mcp.json`).
  New [agent setup](docs/agent-setup.md) guide for Claude Code, Codex, Antigravity and other MCP agents.
- Windows via WSL 2: a [guide](docs/windows-wsl.md) and a `windows-wsl` CI workflow that runs the Linux
  build, mock demos and test suites inside Ubuntu 24.04 on a Windows runner. Native Windows remains unsupported.
- Experimental: `irrigator debug fixture export RUN_DIR --out FILE` writes a redacted replay
  fixture (`irrigator.replay-fixture/v1`) of a run, and `make replay-gate` replays the committed
  dev and held-out fixtures through the real executor path. See [docs/debug-workflow.md](docs/debug-workflow.md).


- Explicit reviewed provider executable migration for paused managed runs,
  preserving original plans, historical bindings, results, and budget receipts.
- Worker boundary snapshots and model schemas for remaining depth, turns,
  helpers, and task capacity; known invalid final-turn waits fail admission.
- `make check-fast` for contributor feedback alongside the unchanged full race
  gate, and a manual four-platform CLI candidate packaging/install workflow.

- Offline managed-plan scaffolding with executable pinning, explicit context-file
  imports, and optional per-profile deadlines. Resume preserves saved call limits.

- Reproducible macOS/Linux CLI archives with source provenance, checksums and
  isolated installation acceptance in the platform workflow.
- Internal checkpoint transaction, attempt executor and immutable artifact-store
  boundaries, wired to local execution and exports, with alternate-adapter
  conformance tests and a staged hosting architecture plan.
- Stable terminal swarm slots, distinct state markers and static/no-color modes.
- Machine-readable command help derived from actual flag definitions.
- A generated plan JSON Schema for editor assistance.
- A first-run tutorial, tool comparison and contributor conduct guidelines.

### Changed

- Coding-cell verification stays bound to the collected commit and branch.
  A verifier that changes either identity leaves the attempt uncertain, even
  when it commits its changes and leaves a clean worktree.
- Antigravity coding cells require correctly typed zero-token usage for a
  pre-session rejection. Malformed or contradictory rejection evidence remains
  uncertain instead of authorizing safe replay.
- First-use help now leads with the credential-free path. The quickstart uses
  a fresh demo directory on each invocation, and demos print inspection and
  starter-plan commands when they finish.
- Added a versioned release checklist covering source gates, native candidate
  archives and promotion of the exact tested bytes.


- `irrigator code` with agy: agy's own time limit or an interruption is `uncertain` (partial work is possible),
  and a run agy rejects before starting (for example an unknown model) is `not_started`; subagent starts appear
  in the cell's progress.
- Integration tests no longer depend on sub-second mock delays: tests that need a mock task to keep running hold
  it open explicitly (`IRRIGATOR_TEST_MOCK_GATE`, test-only, mock backends only) and release it. The Windows
  (WSL) workflow no longer retries failed integration tests and runs them under the race detector like the
  native jobs.
- `approvals notify --via ntfy` (and run notifications over ntfy) refuse the public `ntfy.sh` without
  `IRRIGATOR_NTFY_TOKEN`, since notices carry live approve/deny links. Set the token for a reserved topic, use
  your own server, or set `IRRIGATOR_NTFY_ALLOW_PUBLIC=1` to send anyway.
- The minimum Go version is now 1.26.7 (the `go.mod` directive), required by `charm.land/lipgloss/v2` v2.1.0.
- Source layout: the entry point is now only `main.go` at the module root; the runtime lives in `internal/<domain>`
  packages with unit tests beside them (see [docs/architecture.md](docs/architecture.md)). No change to
  CLI output, JSON schemas or the worker protocol.
- Plain `go test ./...` no longer runs the integration tests: they carry the `integration` build tag.
  Use `go test -tags integration ./...` or `make check-integration` (now unfiltered, whole tree, race
  detector). New gates: `make lint` (golangci-lint) and `make check-exports`.
- Newly scaffolded managed plans use best-effort cost tracking. Unknown cost
  does not block completed work or reserve funds in tracking mode; existing
  enforced plans retain their budget semantics and execution-safety checks.
- Cost telemetry labels USD estimates explicitly, separately from usage and
  externally reconciled charges, and warns when a tracking threshold is exceeded.

- Terminal-first consolidation: the CLI, terminal review/session views and the
  [MCP server](docs/mcp.md) are the supported surfaces.
- **Breaking:** the app-only `panel`, `show` and `host` commands are removed rather than stubbed, and now fail as unknown commands. The legacy installer,
  retained native license notices, unused debug/recording projections,
  and obsolete handoff docs are removed.
- Correctness: `gc` only removes obsolete attempt logs inside a valid, quiescent
  run; it does not reclaim Git worktrees, delete branches, or infer worker
  liveness from a stored controller PID. ACP worktrees, branches and dirty
  content remain for explicit recovery.
- `make check` is the race and vet suite over default (untagged) tests;
  `make check-integration` runs the tagged supervisor/drain tests and
  `make acceptance` aggregates both with tool checks, smoke, demo and the
  swarm durability check.

- Legacy `apply`, `prepare`, and `deliver` require explicit backend selection.
  Managed plans continue to use their declared profiles; resume keeps the
  admitted backend. There is no implicit paid provider.
- `--call-budget` names the per-call limit; `--budget` remains a compatible alias.
- Go 1.26.7 is the minimum supported toolchain (the `go.mod` directive). Older
  reduced-capability fallback builds have been removed; development and CI pin
  Go 1.27.2.
- Terminal rendering and provider environment policy have separate internal modules.

### Fixed

- Managed agy rejections require unambiguous evidence that no session started;
  earlier activity, malformed turn counts and contradictory usage remain uncertain.
- First-use smoke verification uses a private home, registry and local executor,
  independent of the caller's launch and session settings.


- Preserve admitted child graphs and historical spending when retrying failed
  parents; report retry no-ops and backup execution-authority boundaries.

- Reject unreconciled running paid work at the cell-admission boundary, including
  direct internal-worker invocation, without changing safe mock recovery.

- Accept explicit empty turn requests as lane completion while keeping ordinary
  required outputs nonempty; report deterministic nested turn-contract errors.
- Explain structured-output retry exhaustion, invalid context keys, and session
  registry failures with actionable diagnostics.
- Remove incidental subprocess startup deadlines from conversation scope unit
  tests while retaining process-backed history coverage.

- Confirm provider cleanup before replaying uncertain work; explain automatic
  retry exclusions without treating paid providers as replay-safe.
- Preserve billed provider failures, distinguish unknown cost from explicit zero,
  and keep timeout and authentication diagnostics actionable.
- Constrain generated child manifests on the model wire while retaining their
  canonical checkpoint representation and failed-attempt evidence.
- Stop stale status watches after controller loss and accept verified macOS
  system temporary-directory aliases in backups.

- Crash recovery retains valid reported charges even when provider cleanup is
  unconfirmed, while preserving billing uncertainty and replay restrictions.
- Controller errors drain owned workers before returning; unresolved cleanup
  remains explicit rather than authorizing replay.
- Provider receipt publication failures retain uncertain charges and repair
  accounting before unrelated work continues within the remaining allowance.
  Reused sessions cannot exceed the next call's reservation.
- Task names cannot alias active or retired cells on case-insensitive filesystems.
  Artifact exports reject colliding paths and never overwrite an existing file.
- Reinstall checks cached contents against the supplied trusted archive;
  packaging rejects linked output ancestors before creating files.
- Interrupted built-in paid calls no longer replay automatically. Reported costs
  are retained and ambiguous legacy charges remain visible across explicit retry.
- Cancelling a node during acceptance no longer aborts sibling work.
- Claude subprocesses receive a restricted environment instead of unrelated
  credentials and runtime control tokens.
- Plan parse errors identify their source and syntax position; cycle errors list
  unresolved task IDs.

## 1.0.0-rc.4 — Initial source baseline

- Durable local task execution, explicit provider profiles, artifact acceptance,
  recovery, read-only observation, and Claude Code/Codex workflow skills.
- Optional macOS terminal sources and pinned native dependencies.
- MIT license and macOS/Linux verification workflows.
