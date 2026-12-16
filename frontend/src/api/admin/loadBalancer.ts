import { apiClient } from '../client'

export interface Dependency {
  ok: boolean
  error?: string
  ms?: number
  role?: string
  connections?: number
  active?: number
  lock_waiting?: number
  pool_limit?: number
  replay_age_seconds?: number | null
  used_memory?: number
  maxmemory?: number
  connected_clients?: number
  blocked_clients?: number
  keyspace_hits?: number
  keyspace_misses?: number
  evicted_keys?: number
  instantaneous_ops_per_sec?: number
  replication_link?: string
}
export interface NodeTelemetry {
  worker_version?: string
  bundled_worker?: boolean
  management_mode?: string
  ingress?: { configured: boolean; pool?: string; excluded?: string[]; error?: string }
  sampled_at?: number
  error?: string
  pid?: number
  version?: string
  commit?: string
  binary_sha256?: string
  health?: boolean
  ready?: boolean
  traffic_control?: boolean
  maintenance?: boolean
  active_requests?: number | null
  http_ms?: number
  round_trip_ms?: number
  process_memory_bytes?: number
  mutation_in_progress?: boolean
  receive_bytes_per_second?: number
  send_bytes_per_second?: number
  process_cpu_percent?: number
  load_average?: number[]
  cpu_count?: number
  disk_free_bytes?: number
  disk_total_bytes?: number
  database?: Dependency
  redis?: Dependency
  peers?: Array<{ id: string; ok: boolean; tcp_ms: number }>
  traffic?: { requests: number; errors: number; qps: number; available: boolean; truncated: boolean }
}
export interface GatewayNode { id: string; name: string; role: 'full' | 'gateway'; region?: string; stale: boolean; telemetry: NodeTelemetry }
export type TaskKind = 'drain' | 'resume' | 'upgrade' | 'force_upgrade' | 'sync_workers' | 'check_ingress' | 'schema_preview' | 'schema_apply'
export interface ClusterTaskInput {
  id: string
  kind: TaskKind
  node_ids: string[]
  version?: string
  preview_id?: string
  apply_migrations?: boolean
  drain_timeout_seconds?: number
}
export interface DrainTarget { node_id: string; round: number }
export interface DrainProgress extends DrainTarget {
  started_at: number
  waited_seconds: number
  active_requests: number | null
  timeout_seconds: number
  remaining_seconds: number
}
export type DrainDecision = 'continue' | 'force' | 'abort'
export interface ClusterTask extends ClusterTaskInput {
  schema_plan?: { pending: string[]; applied?: string[]; preview_match?: boolean }
  drain_progress?: DrainProgress
  drain_decision?: DrainDecision
  drain_results?: Array<DrainProgress & { outcome: 'abort' | 'force' | 'drained' }>
  target_commit?: string
  state: string
  cancel_requested: boolean
  error?: string
  recovery?: string
  reconciled_at?: number
  created_at: number
  updated_at: number
  steps: Array<{ node_id: string; phase: string; at: number }>
}
export interface ClusterState { configured: boolean; routing_enabled?: boolean; worker_management?: boolean; migration_write_enabled?: boolean; supports_inline_migration_preview?: boolean; controller_version?: string; managed_ingress?: boolean; site_id?: string; drain_timeout_seconds?: number; nodes: GatewayNode[]; tasks: ClusterTask[]; history?: Array<{ at: number; nodes: Record<string, { http_ms?: number; active_requests?: number }> }> }
export interface ClusterRelease { version: string; published_at: string }
const base = '/admin/system/load-balancer'
export async function getClusterState() { return (await apiClient.get<ClusterState>(base)).data }
export async function getClusterReleases() { const data = (await apiClient.get<ClusterRelease[]>(base + '/releases')).data; return Array.isArray(data) ? data : [] }
export async function refreshCluster() { return (await apiClient.post(base + '/refresh', {})).data }
export async function createClusterTask(input: ClusterTaskInput) { return (await apiClient.post<ClusterTask>(base + '/tasks', input)).data }
export async function cancelClusterTask(id: string) { return (await apiClient.post<ClusterTask>(base + '/tasks/' + encodeURIComponent(id) + '/cancel', {})).data }
export async function decideClusterDrain(id: string, target: DrainTarget, decision: DrainDecision) { return (await apiClient.post<ClusterTask>(base + '/tasks/' + encodeURIComponent(id) + '/drain-decision', { decision, node_id: target.node_id, round: target.round })).data }

export async function reconcileClusterTask(id: string) { return (await apiClient.post<ClusterTask>(base + "/tasks/" + encodeURIComponent(id) + "/reconcile", {})).data }
