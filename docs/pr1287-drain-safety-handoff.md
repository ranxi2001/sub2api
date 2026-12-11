# Traffic drain safety handoff: successor PR1289

Status: **BLOCKED pending independent source review and remote regression execution.**
This follow-up does not change the existing PR body or claim SOURCE_CLEAR.
Topology correction: PR1287 is closed/merged at its original head; merge/CI does
not close the blockers. Its writer tree remains preserved. The parent published
the reviewed local checkpoint via `cherry-pick -x` onto production as draft
PR1289, head `a2d371f6a67824d86f752807e597377082c9d202`. Further work belongs only
to `fix/lb-drain-safety-successor-20261211` in the successor sparse worktree.
The parent owns any ordinary push to the same PR1289; no original PR/branch push
is authorized. This writer makes only an ordinary local follow-up commit.
Frozen parent: `766e07fca5fe3bad379a958f14bc258025cc03d0`.
Writer: Codex, sole source writer, no subagents. The parent verified actual model
`gpt-6.1-sol`, effort `ultra`. Fast was requested; actual fast delivery is unproven.

All five findings in the repair brief are accepted. The source changes and
regression sources are listed below; none of these tests were executed locally.

| Finding | Production change | Regression sources |
| --- | --- | --- |
| 1: slash aliases bypass admission/accounting | `http.go` applies gateway normalization before `Lifecycle.Wrap`; the existing registered router, ingress limits and HTTP/2 configuration remain in the chain. | `TestProvideHTTPServerCountsAndRejectsNormalizedBusinessPaths` covers maintenance, accounting, probes/admin and both H2C settings; `TestGatewayRoutesMaintenanceAccountsNormalizedRequests` exercises the production route registration and auth chain. |
| 2: accepted async images outlive the request | Request-context lease acquisition retains total/business counts before 202. Release follows the complete `run` path, including terminal persistence and panic handling. Maintenance does not cancel task contexts or change the gateway/billing path. | `TestAsyncImageSubmissionRetainsLifecycleThroughMaintenanceAndPersistence` uses the real handler and HTTP server, with a store that switches maintenance during creation and blocks terminal storage. `TestAcceptedBusinessTaskSurvivesMaintenanceAndReleasesDrain` covers shutdown waiting and duplicate release. `TestAsyncImageHandlerSubmitAndPoll` checks successful result storage before release and client cancellation independence. |
| 3: post-resume recovery stops without draining | Worker recovery checks schema, re-establishes maintenance, then waits for healthy, capable, confirmed zero-active observations before stop. Timeout/unconfirmed state throws and preserves manual recovery. The controller supplies its drain budget and extends recovery SSH time accordingly. | `test_recovery_reenters_maintenance_and_waits_for_new_stream_before_stop`; `test_recovery_timeout_or_unconfirmed_maintenance_never_stops_or_deletes_artifacts`; `test_resumed_snapshot_failure_requires_recovery_drain_and_stops_next_node`. |
| 4: preflight checks a different runtime configuration | Worker validates a conservative subset of loaded systemd properties, direct argv, explicit config/data paths, file order and running process environment. Undeclared manager database defaults, unsupported sources and drift fail closed. A local digest and repeated read-only migration validation gate installation. No environment values leave the node. | `EnvironmentTests` covers systemd database overrides versus SSH, file mismatch/drift and equal values, inherited database values, unknown/missing unit properties, explicit paths and manager defaults. `test_install_rejects_changed_configuration_before_service_stop`. |
| 5: unknown mutations escape reconciliation | Every mutating phase persists intent before SSH. Timeout/transport/invalid-result uncertainty retains a manual recovery block, skips automatic recovery/cleanup and stops later mutations. Reconciliation requires an explicitly observed free mutation lock; successful reconciliation records the resolved intent. SQLite receipts and cancellation merging remain in use. | `test_standalone_resume_ssh_timeout_persists_manual_reconciliation_gate`; `test_unknown_resume_blocks_mutations_until_successful_reconciliation`; `test_unknown_upgrade_phases_preserve_artifacts_and_stop_mutations` covers stage/drain/install/resume/recover/cleanup. Existing idempotency, restart and cancellation tests remain. |

Other generation entry points inspected statically: video refresh goroutines join
before their handler returns; video receipts use the existing upstream polling
path. Batch-image workers use persistent reserve/ack/requeue, job leases,
heartbeats and stale-active recovery (`batch_image_worker.go` and
`batch_image_worker_runtime.go`, read through `git show` in this sparse tree).
Those recovery paths were not rewritten or represented as proven task loss.

The systemd subset intentionally rejects some valid deployments: wrappers,
arguments, execution flags, hooks, optional or complex environment files,
unsupported namespace/environment sources, missing properties and inconsistent
running state. An unavailable process environment also prevents automatic
recovery. Operators must inspect and recover those nodes manually. Health and
mutation-lock snapshots remain available when dependency configuration cannot be
verified. Real systemd/version compatibility and socket/SSH integration still
require remote evidence; mocked unit tests do not establish those properties.

CI source inspection: `backend-ci.yml` unit shards enumerate all Go packages with
the `unit` build tag, covering the affected server/handler suites. A narrow shard-0
race step explicitly invokes the drain/async-image regression names. The existing
`release-helpers` job already discovers `deploy/lb-controller/test_*.py`, and
`.github/ci/scopes.json` selects that job for `deploy/**`; no additional Python
CI entry was needed. These checks have not been run for this local commit.

The four PR-added screenshot PNGs are deleted by a follow-up commit, preserving
author history. `screenshots/load-balancer/README.md` links the parent's native
attachments and identifies their existing capture/mock boundary.

Local verification: static diff review and `git diff --check` only. No install,
test, lint, typecheck, formatter, build, application, remote write or subagent was
used. Source additions stay below the 100 MB budget; root free space remained
6.0 GB at the last check. Sparse checkout was not expanded.

First unpassed gate remains independent confirmation that every real business
entry and accepted task drains safely. The parent reviewer owns the independent
source review and any subsequent ordinary push to successor PR1289. Remote
CI then owns test/build/lint/race execution; the parent owns review of those
results and any isolated systemd/SSH integration evidence. This writer performs
only the local commit and reports its SHA and final dirty state separately.

## Successor independent review follow-up

All four blockers against `a2d371f6a67824d86f752807e597377082c9d202` are accepted.
The original path-normalization and recovery re-drain conclusions remain scoped
static findings; their production paths were not rewritten in this follow-up.

| Successor blocker | Focused production repair | Added regressions (unexecuted) |
| --- | --- | --- |
| Terminal storage error releases image responsibility | `image_task_handler.go` releases only on confirmed terminal persistence. Three bounded storage/offload attempts observe an existing terminal record before rewriting; exhausted attempts retain the process drain count. Gateway execution and settlement stay outside the retry path. | `TestAsyncImageTerminalStoreFailureRetainsDrainUntilRecovery`, `TestAsyncImageTerminalStoreOutageKeepsDrainBlocked`, `TestAsyncImageHandlerTerminalStorageRecoveryDoesNotReplayGeneration` (including lost write reply). |
| Namespace can select another localhost database | `node.environment` rejects private/path/joined network namespace launches and requires matching live worker/service/PID 1 namespace identities, refusing unknown identity. | `test_network_namespace_launch_settings_are_rejected`, `test_equal_argv_environment_and_config_cannot_hide_network_namespace_mismatch`, `test_manager_namespace_mismatch_and_unknown_identity_fail_closed`. |
| Worker state-unconfirmed result escapes the unknown gate | `traffic_state_unconfirmed` joins `UNKNOWN_RESULTS`; persisted intent/manual reconciliation survives standalone resume without automatic re-mutation. | `test_real_worker_unconfirmed_resume_blocks_without_automatic_remutation` drives real worker marker removal/signaling/error through `Controller.remote`'s JSON response handling. |
| Terminal cleanup intent loses admission/restart protection | Startup/admission inspect every receipt's independent pending-intent barrier; older receipts remain addressable by ID. Cleanup stays nonterminal across command gaps; live work cannot be reconciled. | `test_terminal_pending_cleanup_blocks_concurrent_submit_and_live_reconcile`, `test_terminal_pending_cleanup_survives_restart_and_history_retention`, `test_upgrade_cleanup_stays_nonterminal_between_pending_intents`. |

Exhausted image persistence is explicitly fail-closed, not a durable recovery
handoff: the in-memory payload/body reservation is released, the retained drain
count cannot automatically clear, and operators must inspect result/billing state
before any separately authorized recovery. See `load-balancer.md` for the retry
budgets, repeated offload boundary and forced-restart limitations. Nothing claims
terminal success or permits generation/settlement replay after storage failure.

The existing narrow remote Go race command now explicitly includes all three new
image regressions; Python discovery still runs all controller/worker test sources.
Local validation for this follow-up is static source review and
`git diff --check` only. No tests, installs, builds, lint, typecheck, formatter,
application, remote writes, subagents, production, paid calls, release or deployment
were run. The sparse checkout is unchanged and the source/log budget remains below
100 MB. First unmet gate: parent independent source re-review of these four
repairs, followed by remote CI and isolated runtime evidence. The existing PR's
merge/CI state is not evidence that those gates passed.
