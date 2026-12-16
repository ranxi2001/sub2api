# Current-site load balancer control panel

`/admin/load-balancer` provides node status, traffic drain/resume, rolling release
upgrades, network connectivity, PostgreSQL/Redis health and durable task history.
It manages the **current site's fixed inventory**. It does not manage another
site's database or edit external DNS/LB weights.

When `SUB2API_LB_SOCKET` is configured, legacy single-node update, rollback and
restart actions are rejected to prevent racing the cluster controller.

The application proxies authenticated, audited admin requests to a local Unix
socket. A separate systemd controller performs bounded SSH operations using a
root-owned inventory. Application or browser restarts do not stop a controller
task. Controller restarts mark unfinished tasks **interrupted**; operators must
reconcile the nodes then use the read-only task reconciliation action after all targets are healthy, ready, and no remote mutation lock is held. Until that succeeds, new mutations are blocked. No uncertain command is replayed.

## Installation

Install the files in `deploy/lb-controller/` to `/opt/sub2api-lb/`. The controller
requires Python 3.10+, OpenSSH and a private state directory. Each managed node
requires systemd, Python 3.10+, PyYAML, psycopg2 and `redis-cli`. Nodes must already
run a release that advertises `X-Sub2API-Traffic-Control: 1` on `/health` before
traffic or rolling upgrade actions are enabled. Bootstrap that release with the
normal SSH deployment procedure.

1. Create a dedicated `sub2api-lb` group and add the application's systemd service
   user. Use a separate controller and inventory for each site.
2. Install the sample inventory at `/etc/sub2api-lb/config.json`, owned by root,
   mode 0600. Replace every placeholder. Specify the actual service, binary,
   data directory, config path, literal local health address and architecture.
   Staging uses `/var/lib/sub2api-lb-artifacts` by default. If the binary is on
   another filesystem, set `artifact_dir` to a root-owned private directory on
   that filesystem; all ancestors must be root-owned and non-writable by other
   users. Current application version probes run as the service user.
   Include all effective systemd environment files in `env_files`, in precedence
   order. For a pinned HA gateway set `migration_manifest` to its JSON pin file.
   Rolling upgrades require an inspectable direct `ExecStart` of `binary_path`
   without arguments, wrappers, execution flags or start/stop hooks. Set both
   `CONFIG_FILE` and `DATA_DIR` explicitly in the service environment to the
   inventory paths. The worker checks loaded systemd properties, environment-file
   order and `/proc` command/environment agreement. Environment files support
   single-line unquoted `KEY=value` assignments with simple literal values;
   optional files, escapes, multiline values and unsupported namespaces or
   environment sources are rejected with fixed diagnostic codes. This strict
   subset can reject otherwise valid systemd configurations. Environment values
   remain on the node. Schema preflight never uses the SSH login environment.
   `PrivateNetwork`, `NetworkNamespacePath` and `JoinsNamespaceOf` launches are
   unsupported. The worker also compares the live service, worker and PID 1
   network namespace identities; mismatch or inability to inspect them blocks
   upgrade even when the binary, argv, environment and config are identical.
3. Install a root-owned SSH config and key under `/etc/sub2api-lb/`; explicitly
   enroll host keys. `StrictHostKeyChecking=yes` and `BatchMode=yes` are enforced.
   SSH destinations come only from this inventory. If using the sample unit's
   `ProtectHome=true`, keep SSH keys, known_hosts and config under `/etc/sub2api-lb`.
   The SSH account must have permission to run the fixed worker as root. The
   browser never receives these credentials or chooses a host/command.
4. Install `sub2api-lb-controller.service`, then enable/start that service.
   Give the application `SUB2API_LB_SOCKET=/run/sub2api-lb/controller.sock` in a
   systemd drop-in and restart it to pick up the group and environment.
5. Configure **every external load balancer** to check `/readyz`, including the
   actual private bind address. `/health` remains liveness. A controller cannot
   guarantee removal from an external LB that ignores readiness. Set
   `readiness_lb_confirmed=true` in the root-owned inventory only after this
   integration is verified; the default disables drain and upgrade.
6. Open the panel and verify node names, roles, versions and dependency probes.
   Peer TCP targets must be declared in the root inventory; they are not arbitrary
   browser-provided probe destinations. Do not expose the controller socket as a
   public HTTP service.

The sample unit runs independently with 256 MiB MemoryMax. It never compiles code.
It uses one site-wide task at a time plus a per-node service lock. Metrics refresh
approximately every 15 seconds, with four bounded SSH workers. An unreachable
node becomes stale/unavailable rather than retaining an actionable green status.

## Drain and resume

Maintenance is distinct from shutdown. A persistent `lb-maintenance` marker in
the application's data directory withdraws `/readyz` and rejects new inference
requests. Management endpoints remain available; existing SSE/WS handlers keep
their contexts. The worker writes/removes the marker atomically and signals only
the configured systemd main process. Nodes without the capability header never
receive these signals.

The controller verifies that another node is ready before draining. It waits for
active business handlers and accepted asynchronous image tasks to reach zero.
Image tasks retain their independent context through execution and terminal result
persistence, including submissions admitted just before maintenance begins.
Terminal persistence has three attempts, separated by one second, each with the
configured image execution timeout as its context budget (default 30 minutes).
Only result offload/storage is retried; generation and settlement are not replayed.
A terminal record observed after a lost write reply is accepted without rewriting
it. Object-storage offload can be repeated under its existing task/index keys.
If all attempts fail, the worker releases its body reservation but **keeps its
drain count for the lifetime of that process** and logs the task ID with
`image_task.persistence_unresolved_drain_retained`. There is no durable result
handoff or automatic restart recovery for this exhausted case; transient Redis
recovery after the retry budget does not clear the retained count. Operators must
reconcile the task/result and billing state manually. A forced restart can lose
the unpersisted result and must not be treated as safe drain or trigger automatic
generation/settlement replay. A storage implementation that ignores cancellation
can outlast the context budget; its drain count remains held while it runs.
At timeout it resumes the node and stops
the task; it does not force-kill long requests. Administrative drain survives an
application restart until explicitly resumed. Resume does not cancel a real
process shutdown. Network partition and LB propagation can still interrupt users;
this is not a zero-downtime guarantee.

## Upgrades and recovery

Only stable releases from `ranxi2001/sub2api` are accepted. A task pins the release
commit and GitHub asset SHA-256 once; each node's architecture chooses a matching
archive. All selected nodes prepare and validate the new binary before any drain.
The node's current binary must also match an available official release so the
worker can prefetch and verify a recovery artifact. Existing production binaries
are not copied as backups.

The target binary must advertise the maintenance protocol with
`-lb-capabilities`. Downgrades and targets without this capability are rejected.
At least 1.2 GiB free staging space is required per node.

Before traffic changes the target binary runs `-check-migrations`, the existing
read-only application validator. Pending or incompatible migrations block the
rollout. Apply and assess such migrations in a separate reviewed deployment;
this panel never performs automatic database promotion, cache flushes, schema
rollback or unsafe downgrade.
The worker stores a local configuration digest and rechecks the effective service
environment, config contents and read-only migration validator before stopping
the service. A changed or unprovable configuration blocks installation.

Gateways are upgraded before full nodes, one node at a time. Installation holds
a node lock, rechecks the original binary digest, drains, stops the exact service,
updates a configured migration-manifest binary pin, atomically swaps the binary,
and starts the service. Health, database, Redis, running commit/hash and readiness
must pass before traffic is restored and the next node proceeds. The maintenance
marker stays present across the restart so a newly started process is not admitted
before verification.

The force-upgrade action skips the external `/readyz` confirmation and the
last-ready-node check, and does not wait for active requests to finish. It still
marks the node for maintenance and restarts targets one at a time; requests
routed to a target during restart may fail, and the site may be unavailable if
no other backend can serve traffic. Official artifacts, migration compatibility,
node locks, post-upgrade verification and failure recovery remain required.

On failure, the controller stops the rollout and tries the prefetched official
old artifact, checks schema compatibility, re-enters maintenance and confirms zero
active work before any recovery stop, restores the binary pin, verifies
health and resumes traffic. If recovery cannot be verified, the task clearly
requires manual recovery and leaves subsequent nodes untouched. Cancellation is
honored at safe boundaries; an in-progress install/recovery is allowed to finish.
Task IDs are idempotent; a duplicate ID with a different payload is rejected.
Recovery drain timeout, unavailable runtime configuration or an unconfirmed
maintenance state leaves the node and recovery files for manual recovery. Every
mutation persists its intent before SSH. A lost, timed-out or invalid reply during
stage, drain, resume, install, recovery or cleanup blocks further mutations and
automatic artifact cleanup until successful live reconciliation. This applies to
standalone resume as well as upgrades, and survives controller restart.
`traffic_state_unconfirmed` is an unknown result even when SSH returned normally:
the marker/signal mutation may already have happened. No automatic retry or
compensating mutation is issued before reconciliation. Pending mutation intent
blocks new tasks independently of receipt state and any older reconciliation
timestamp. Admission and restart checks inspect all receipts, while the UI still
shows only the latest 100. Cleanup remains nonterminal between SSH commands, and
reconciliation refuses live nonterminal tasks or an observed active/unknown
remote mutation lock. ID-based receipt lookup still finds older pending work.

## Measurement boundaries

- Active requests include running inference handlers, streaming and WebSocket
  handlers, and accepted asynchronous image work until terminal result storage.
  Persistent batch-image queues retain their existing lease/stale-work recovery;
  video generation receipts retain their existing upstream polling path. Those
  mechanisms are separate from the in-process asynchronous image lease.
  QPS/errors are bounded recent completion log counts;
  truncated samples are labeled. They are not billing/SLA measurements.
- HTTP probe duration, node-to-database/Redis round trips and configured peer TCP
  handshake times are separate. None is advertised as model TTFT or bandwidth.
- PostgreSQL shows current database connections, lock waits, role and age of the
  last replay. Replay age alone does not measure replication byte lag on an idle
  replica. No query text, passwords or customer data are returned.
- Redis counters belong to the whole connected instance; shared instances may
  appear on multiple node cards. Hit rate and evictions are cumulative counters.
- Initial host metrics need two observations for CPU/network rate calculations.

Deployment inventory is trusted root configuration. Verify it when changing site
roles, database failover, bind addresses, service environment or storage mounts.
A healthy page is not evidence that a node has received real inference traffic.

## Package enrollment

Linux release archives include the controller, SSH worker launcher and Nginx
traffic driver under `deploy/lb-controller/`. On each enrolled host, the normal
installer accepts `SUB2API_LB_SITE=<site-id>`. It checks the selected official
archive against GitHub's asset digest and installs the launcher separately from
the service-user-owned application directory. The initial host enrollment
requires root-owned `/etc/sub2api-lb/<site>/node.json`, a dedicated restricted
SSH key labeled `sub2api-lb-<site>`, and, on the controller, the matching
`config.json` and trusted SSH configuration. Existing release-pinned site
adapters retain their service/environment and migration checks. An unknown key
restriction or a mismatched inventory stops adoption. Enrollment happens once
per host; subsequent worker releases are installed from the web panel.

Under **Traffic** or **Upgrades**, select a stable component version and choose
**Install or update workers**. The controller updates gateways first, reads
back their running worker commit, then switches its own version. Updating the
management runtime does not install or restart the application. The independent
systemd service and task database survive browser and application restarts.
An archive predating the bundled runtime produces a specific task error.
Controller and node version pointers are separate and site-scoped.

Choose **Check and enable traffic switching** to discover enrolled Nginx model
pools and compare each backend's local health instance ID with the registered
application processes. All listed entries must verify before ordinary draining
is enabled. The controller's `ingress_nodes` defaults to all enrolled nodes;
declare the complete set of ingress owners when other hosts only run applications.
The node inventory can specify `nginx_pool_file` (a basename under
`/etc/nginx/conf.d/`) and `ingress_domain`. Otherwise the driver looks for a
site-named pool and virtual host. Pools must use literal IPv4 endpoints and
supported server directives. Applications must expose the per-process
`X-Sub2API-Instance` health header. Unknown members, a single-backend pool or
an ambiguous configuration do not unlock routing. DNS failover and any other
external traffic paths require independent enrollment or verification.

For planned maintenance the controller withdraws a node from the enrolled
pools, checks that another identified backend is ready, reloads Nginx and
verifies a new worker generation. It then stops new application work and waits
for existing requests to finish. After the application is ready, the original
pool weights are restored. Concurrent config edits stop the operation. Force
upgrade remains a separate, explicitly confirmed operation and may interrupt
requests. Database schema compatibility is checked before application
installation. Physical connectivity failures and credentials external to the
site still require the responsible infrastructure owner.

**Check release database requirements** produces a read-only task listing
the exact pending SQL files and a fingerprint of the target commit, live
database identity and applied checksums. All registered nodes must identify
the same database; its application roles need read access to
`pg_control_system()`. **Apply listed migrations** requires a completed
preview, one authoritative full node and a separate confirmation. Each worker
checks the plan again. Only the verified target binary executes
`-migrate-only`, and enrolled startup guards are refreshed after the journal
matches the catalog. Approved retired names require a root-owned
`legacy-migrations.json` with their exact SHA-256 values. Binary rollback
cannot undo a database migration. Debian-family enrolled nodes can install
missing PyYAML, psycopg2 and redis-cli distribution packages during worker sync.

Rolling upgrades run an all-node schema preview before preparing artifacts. The
root-owned inventory defaults `migration_write_enabled` to false; an
administrator must explicitly enable it before migration writes are accepted.
With it enabled, a bundled controller advertising `supports_inline_migration_preview`
can apply pending migrations under standing site authorization: omit both
`preview_id` and `apply_migrations` from a rolling or force upgrade. Explicit
`apply_migrations: false` never authorizes a write. A `preview_id` binds the task
to that completed all-node preview rather than opting into automatic writes.
With writes disabled, inspect the target on all nodes first. A still-clean plan
allows a read-only upgrade of any selected nodes; a pending or changed plan
stops the task before staging or draining. To write a pending plan, enable the
inventory setting and select every enrolled node. Standalone schema application
always requires explicit confirmation.

The panel uses controller capabilities, not the application version. With the
v2.29.6 controller it keeps the explicit rolling-upgrade confirmation for a
pending plan. That controller cannot accept a clean read-only preview reference;
update the site controller first instead of granting write access as a workaround.
Only nodes needing a new binary are drained. The controller applies the
preview-bound plan on the single full node and verifies the resulting journal and
guard manifest on every enrolled node before staging application binaries. Unknown
or altered migration history stops the task without applying migrations. Migration
application is not undone by application rollback. If verification is interrupted,
the task requires live reconciliation across all nodes before cleanup or new
mutations; it never assumes a partially applied migration can be rolled back.

The upgrade page accepts a per-round drain timeout from 10 to 3600 seconds
(defaulting to the enrolled controller setting). While draining, the current
node, elapsed time and observed active-request count stay visible across the
routing, upgrade and task tabs. At timeout, the task remains paused: an operator
can wait another round, force the current upgrade node through the existing
service stop, install and recovery checks, or abort and restore traffic. Force can
interrupt long requests and is only offered for upgrade tasks; standalone drain
tasks can continue waiting or abort. Decisions are bound to the displayed node
and timeout round; stale dialogs cannot target a later node. If requests finish
while a decision is being made, the normal drain wins over a force choice, while
an explicit abort is honored and traffic is restored.

The normal installer automatically adopts matching sites that already have the
release-pinned write worker or bundled launcher registered for the installed
binary. Explicit root enrollment is required for previously read-only sites.
For a single-origin traffic policy, the enrolled edge may specify
`nginx_backup_addresses` mapping registered peer node IDs to approved, reachable
IPv4 service endpoints. The web check verifies each peer's live instance ID.
Standby entries are added as Nginx backup servers only during planned withdrawal
and disappear when restoring the original configuration.
