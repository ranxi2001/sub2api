// Diagnostic output is a fixed vocabulary, never redacted copies of raw data.
// Docker state errors and bounded server logs may contain credentials: keep them
// in memory and return only these allowlisted categories/typed scalar fields.
import { spawnSync } from 'node:child_process'

const stages = [
  ['auto_setup_started', 'auto setup mode enabled'],
  ['database_probe', 'testing database connection'],
  ['database_connected', 'database connection successful'],
  ['redis_probe', 'testing redis connection'],
  ['redis_connected', 'redis connection successful'],
  ['database_initializing', 'initializing database'],
  ['database_initialized', 'database initialized successfully'],
  ['admin_bootstrap', 'creating admin user'],
  ['config_writing', 'writing configuration file'],
  ['config_written', 'configuration file created'],
  ['install_lock_created', 'installation lock created'],
  ['auto_setup_completed', 'auto setup completed successfully'],
  ['pricing_download', '[pricing] downloading from'],
  ['pricing_fallback', '[pricing] initial load failed'],
  ['pricing_initialized', '[pricing] service initialized'],
  ['server_listening', 'server started on'],
]
const errorSignatures = [
  ['auto_setup_failed', /auto setup failed/i],
  ['config_load_failed', /failed to load config|read config error|unmarshal config error/i],
  ['config_validation_failed', /validate config|config validation/i],
  ['logger_init_failed', /failed to initialize logger|logger bootstrap init failed/i],
  ['application_init_failed', /failed to initialize application/i],
  ['listen_failed', /failed to start (?:setup )?server|address already in use/i],
  ['database_connect_failed', /database connection failed|failed to connect to database|ping target database failed/i],
  ['database_auth_failed', /password authentication failed/i],
  ['database_missing', /database .* does not exist/i],
  ['redis_connect_failed', /redis connection failed/i],
  ['migration_failed', /migration(?:s)? failed|failed to (?:apply|execute).*migration/i],
  ['migration_checksum_mismatch', /checksum mismatch/i],
  ['schema_not_null', /violates not-null constraint/i],
  ['schema_duplicate', /duplicate key value violates unique constraint|already exists/i],
  ['schema_missing_relation', /relation .* does not exist/i],
  ['schema_missing_column', /column .* does not exist/i],
  ['permission_denied', /permission denied/i],
  ['read_only_filesystem', /read-only file system/i],
  ['disk_full', /no space left on device/i],
  ['executable_unavailable', /exec format error|executable file not found|exec.*no such file/i],
  ['connection_refused', /connection refused/i],
  ['dns_failure', /no such host|name resolution|bad address/i],
  ['network_unreachable', /network is unreachable|no route to host/i],
  ['timeout', /timed out|deadline exceeded/i],
  ['tls_trust_failure', /certificate signed by unknown authority/i],
  ['process_panic', /panic:|fatal error:/i],
]
const dockerStatuses = new Set(['created', 'running', 'paused', 'restarting', 'removing', 'exited', 'dead'])

function errorClasses(text) {
  return errorSignatures.filter(([, pattern]) => pattern.test(text)).map(([code]) => code)
}

// Never propagate Error, stdout, stderr, signal names or Docker argv to callers.
function capture(args) {
  try {
    const result = spawnSync('docker', args, {
      encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], timeout: 5000, maxBuffer: 262144,
    })
    // docker logs can successfully return the application's logs on stderr.
    const text = String(result.stdout || '') + '\n' + String(result.stderr || '')
    return { ok: result.status === 0, text: text.slice(-262144) }
  } catch { return { ok: false, text: '' } }
}

function state(name) {
  // Only these four fields are read. No full inspect, env, mounts or config.
  const result = capture(['inspect', '--format', '{"status":{{json .State.Status}},"exit_code":{{json .State.ExitCode}},"oom_killed":{{json .State.OOMKilled}},"error":{{json .State.Error}}}', name])
  if (!result.ok) return { available: false, error_classes: errorClasses(result.text) }
  try {
    const raw = JSON.parse(result.text)
    return {
      available: true,
      status: dockerStatuses.has(raw.status) ? raw.status : 'unclassified',
      exit_code: Number.isInteger(raw.exit_code) && raw.exit_code >= 0 && raw.exit_code <= 255 ? raw.exit_code : null,
      oom_killed: typeof raw.oom_killed === 'boolean' ? raw.oom_killed : null,
      error_present: typeof raw.error === 'string' && raw.error.length > 0,
      error_classes: errorClasses(typeof raw.error === 'string' ? raw.error : ''),
    }
  } catch { return { available: false, error_classes: ['state_unparseable'] } }
}

export function probeFailure(error) {
  const codes = new Set(['ECONNREFUSED', 'ECONNRESET', 'EHOSTUNREACH', 'ENETUNREACH', 'ETIMEDOUT', 'ENOTFOUND'])
  const code = error?.cause?.code || error?.code
  if (codes.has(code)) return code
  if (error?.name === 'TimeoutError' || error?.name === 'AbortError') return 'TIMEOUT'
  return 'UNCLASSIFIED_CONNECTIVITY'
}

export function startupDiagnostics(prefix) {
  const server = `${prefix}-server`
  const logs = capture(['logs', '--tail', '200', server])
  const lower = logs.text.toLowerCase()
  const internal = capture(['exec', server, 'wget', '-S', '-T', '2', '-O', '/dev/null', 'http://127.0.0.1:8080/health'])
  const status = internal.text.match(/HTTP\/\d(?:\.\d)?\s+([1-5]\d{2})/)?.[1]
  return {
    schema: 1,
    containers: { server: state(server), postgres: state(`${prefix}-pg`), redis: state(`${prefix}-redis`) },
    server_logs: {
      collection: logs.ok ? 'complete_bounded_tail' : 'unavailable_or_bounded_partial',
      observed_stages: stages.filter(([, marker]) => lower.includes(marker)).map(([code]) => code),
      error_classes: errorClasses(logs.text),
      // SQLSTATE is accepted only from this closed list; no captured database
      // identifiers, SQL, filenames, addresses, messages or connection strings.
      sqlstates: ['23502', '23505', '42P01', '42703', '28P01', '3D000', '53300', '57P03']
        .filter(code => new RegExp(`SQLSTATE[ :"=]+${code}\\b`, 'i').test(logs.text)),
    },
    container_local_health: { command_succeeded: internal.ok, http_status: status ? Number(status) : null, error_classes: errorClasses(internal.text) },
  }
}
