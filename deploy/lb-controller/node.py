"""Fixed SSH worker. Only root-owned controller inventory selects hosts/paths.

Inputs/outputs are bounded JSON. Credentials never leave the node. There is no
shell interpolation, arbitrary command endpoint or frontend-selected URL.
"""
import hashlib
import fcntl
import json
import os
from pathlib import Path
import pwd
import re
import shlex
import shutil
import socket
import subprocess
import tarfile
import tempfile
import time
import urllib.request
import urllib.parse

OLD_REPO = 'https://api.github.com/repos/ranxi2001/sub2api'
ALLOWED_HOSTS = {'github.com', 'api.github.com', 'release-assets.githubusercontent.com', 'objects.githubusercontent.com'}
MAX_ARCHIVE = 500 * 1024 * 1024


def run(argv, timeout=15, env=None, check=True):
    p = subprocess.run(argv, capture_output=True, text=True, timeout=timeout, env=env)
    if check and p.returncode:
        raise RuntimeError('command_failed:' + Path(argv[0]).name)
    return p


def digest(path):
    h = hashlib.sha256()
    with open(path, 'rb') as stream:
        for block in iter(lambda: stream.read(1048576), b''):
            h.update(block)
    return h.hexdigest()


def identity(path, node=None):
    if node is None:
        p = run([str(path), '-version'], check=False)
    else:
        username = unit(node).get('User') or 'root'
        account = pwd.getpwnam(username)
        p = subprocess.run([str(path), '-version'], capture_output=True, text=True, timeout=15,
                           user=account.pw_uid, group=account.pw_gid, extra_groups=[])
    match = re.search(r'Sub2API (\S+) \(commit: ([a-f0-9]{40})', p.stdout + p.stderr)
    if p.returncode or not match:
        raise RuntimeError('version_unavailable')
    return {'version': match[1], 'commit': match[2]}


def unit(node):
    out = run(['systemctl', 'show', node['service'], '-p', 'MainPID', '-p', 'ActiveState', '-p', 'SubState', '-p', 'User', '-p', 'ActiveEnterTimestampMonotonic'])
    return dict(line.split('=', 1) for line in out.stdout.splitlines() if '=' in line)


def probe(node):
    # Local node health is only probed at the administrator's literal IP/port.
    started = time.monotonic()
    result = {'health': False, 'ready': False, 'traffic_control': False, 'maintenance': None, 'active_requests': None}
    for endpoint in ('health', 'readyz'):
        try:
            with urllib.request.urlopen(node['health_url'] + '/' + endpoint, timeout=3) as r:
                result['health' if endpoint == 'health' else 'ready'] = r.status == 200
                if endpoint == 'health':
                    result['instance'] = r.headers.get('X-Sub2API-Instance', '')
                    result['traffic_control'] = r.headers.get('X-Sub2API-Traffic-Control') == '1'
                    result['maintenance'] = r.headers.get('X-Sub2API-Maintenance') == 'true'
                    value = r.headers.get('X-Sub2API-Active-Requests')
                    result['active_requests'] = int(value) if value and value.isdigit() else None
        except Exception:
            pass
    result['http_ms'] = round((time.monotonic() - started) * 1000, 2)
    return result


def dependencies(node):
    import yaml
    try:
        cfg = yaml.safe_load(Path(node['config_path']).read_text())
        env = environment(node)
    except Exception:
        # Preserve health/lock observations for manual recovery/reconciliation
        # even when the unit cannot satisfy the stricter upgrade preflight.
        return {'database': {'ok': False, 'error': 'service_configuration_unverified'},
                'redis': {'ok': False, 'error': 'service_configuration_unverified'}}
    for section, fields in {'database': ('host', 'port', 'dbname', 'user', 'password', 'sslmode'), 'redis': ('host', 'port', 'password', 'username', 'db')}.items():
        for field in fields:
            key = section.upper()+'_'+field.upper()
            if key in env:
                cfg[section][field] = env[key]
    result = {'database': {'ok': False}, 'redis': {'ok': False}}
    try:
        import psycopg2
        db = dict(cfg['database'])
        started = time.monotonic()
        with psycopg2.connect(host=db['host'], port=db.get('port', 5432), dbname=db['dbname'], user=db['user'], password=db.get('password', ''), sslmode=db.get('sslmode', 'disable'), connect_timeout=3, options='-c default_transaction_read_only=on -c statement_timeout=2000 -c lock_timeout=1000 -c work_mem=4MB') as conn:
            with conn.cursor() as c:
                c.execute('SELECT pg_is_in_recovery(), CASE WHEN pg_is_in_recovery() THEN extract(epoch FROM now()-pg_last_xact_replay_timestamp()) ELSE NULL END')
                replica, lag = c.fetchone()
                c.execute("SELECT count(*),count(*) FILTER(WHERE state='active'),count(*) FILTER(WHERE wait_event_type='Lock') FROM pg_stat_activity WHERE datname=current_database()")
                total, active, waiting = c.fetchone()
        result['database'] = {'ok': True, 'ms': round((time.monotonic()-started)*1000, 2), 'role': 'replica' if replica else 'primary', 'replay_age_seconds': float(lag) if lag is not None else None, 'connections': total, 'active': active, 'lock_waiting': waiting, 'pool_limit': db.get('max_open_conns')}
    except Exception:
        result['database']['error'] = 'database_probe_failed'
    try:
        rd = cfg['redis']
        env = dict(os.environ, REDISCLI_AUTH=str(rd.get('password') or ''))
        cmd = ['redis-cli', '--raw', '-h', str(rd['host']), '-p', str(rd.get('port', 6379)), '-n', str(rd.get('db', 0))]
        if rd.get('username'):
            cmd += ['--user', str(rd['username'])]
        started = time.monotonic()
        ping = run(cmd + ['PING'], timeout=3, env=env)
        if ping.stdout.strip() != 'PONG':
            raise RuntimeError('redis_ping_failed')
        ms = round((time.monotonic()-started)*1000, 2)
        output = run(cmd + ['INFO'], timeout=3, env=env).stdout
        info = dict(line.split(':', 1) for line in output.splitlines() if ':' in line and not line.startswith('#'))
        keys = ('connected_clients', 'blocked_clients', 'used_memory', 'maxmemory', 'keyspace_hits', 'keyspace_misses', 'evicted_keys', 'instantaneous_ops_per_sec', 'master_repl_offset', 'slave_repl_offset')
        result['redis'] = {'ok': True, 'ms': ms, 'role': info.get('role'), 'replication_link': info.get('master_link_status'), 'pool_limit': rd.get('pool_size'), **{k: int(info[k]) for k in keys if info.get(k, '').isdigit()}}
    except Exception:
        result['redis']['error'] = 'redis_probe_failed'
    return result


def snapshot(node):
    info = unit(node)
    pid = info.get('MainPID', '0')
    result = {'sampled_at': time.time(), 'service_state': info.get('ActiveState'), 'pid': int(pid), **probe(node)}
    if pid != '0':
        result.update(identity('/proc/' + pid + '/exe', node))
        result['binary_sha256'] = digest('/proc/' + pid + '/exe')
        stats = Path('/proc/' + pid + '/status').read_text()
        rss = re.search(r'^VmRSS:\s+(\d+)', stats, re.M)
        result['process_memory_bytes'] = int(rss[1])*1024 if rss else None
        result['process_cpu_seconds'] = sum(float(v) for v in Path('/proc/'+pid+'/stat').read_text().rsplit(')',1)[1].split()[11:13]) / os.sysconf('SC_CLK_TCK')
    result['load_average'] = list(os.getloadavg())
    result['cpu_count'] = os.cpu_count()
    fs = os.statvfs(str(Path(node['binary_path']).parent))
    result['disk_free_bytes'] = fs.f_bavail*fs.f_frsize
    result['disk_total_bytes'] = fs.f_blocks*fs.f_frsize
    result['uptime_seconds'] = float(Path('/proc/uptime').read_text().split()[0])
    net = [line.split(':',1)[1].split() for line in Path('/proc/net/dev').read_text().splitlines() if ':' in line and not line.strip().startswith('lo:')]
    result['rx_bytes'] = sum(int(row[0]) for row in net)
    result['tx_bytes'] = sum(int(row[8]) for row in net)
    with open('/run/lock/sub2api-lb-'+node['service']+'.lock', 'w') as mutation_lock:
        try:
            fcntl.flock(mutation_lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            result['mutation_in_progress'] = False
        except BlockingIOError:
            result['mutation_in_progress'] = True
    result.update(dependencies(node))
    result['traffic'] = traffic(node)
    # Fixed-path readiness checks only. No arbitrary network targets from UI.
    result['peers'] = []
    for peer in node.get('peers', []):
        start = time.monotonic()
        try:
            with socket.create_connection((peer['ip'], peer['port']), timeout=2):
                ok = True
        except OSError:
            ok = False
        result['peers'].append({'id': peer['id'], 'ok': ok, 'tcp_ms': round((time.monotonic()-start)*1000, 2)})
    return result


def traffic(node):
    # One bounded recent window, metadata only; no raw messages or IPs returned.
    out = run(['journalctl', '-u', node['service'], '--since', '1 minute ago', '--no-pager', '-n', '10000', '-o', 'json'], timeout=8, check=False)
    lines = out.stdout.splitlines()
    counts = {'requests': 0, 'errors': 0, 'latency_ms_sum': 0, 'window_seconds': 60, 'truncated': len(lines)>=10000}
    for line in lines:
        try:
            message = json.loads(line).get('MESSAGE', '')
            if 'http request completed' not in message:
                continue
            record = json.loads(message[message.index('{'):])
            if not str(record.get('path', '')).startswith(('/v1/', '/responses', '/messages')):
                continue
            counts['requests'] += 1
            counts['errors'] += int(record.get('status_code', 0)) >= 400
            counts['latency_ms_sum'] += max(0, float(record.get('latency_ms', 0)))
        except (TypeError, ValueError, KeyError):
            continue
    counts['available'] = out.returncode == 0
    counts['qps'] = counts['requests']/60
    return counts


def maintenance(node, enabled):
    status = probe(node)
    if not status['traffic_control']:
        raise RuntimeError('traffic_control_not_supported')
    marker = Path(node['data_dir']) / 'lb-maintenance'
    if enabled:
        atomic_write(marker, b'maintenance\n', 0o644)
    else:
        marker.unlink(missing_ok=True)
    run(['systemctl', 'kill', '--kill-whom=main', '--signal=SIGUSR1' if enabled else '--signal=SIGUSR2', node['service']])
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        value = probe(node)
        if value['maintenance'] == enabled and value['health'] and (enabled or value['ready']):
            return value
        time.sleep(.3)
    raise RuntimeError('traffic_state_unconfirmed')


def atomic_write(path, data, mode=0o600):
    fd, temp = tempfile.mkstemp(prefix='.lb-', dir=str(path.parent))
    try:
        with os.fdopen(fd, 'wb') as f:
            f.write(data)
            f.flush()
            os.fsync(f.fileno())
        os.chmod(temp, mode)
        os.replace(temp, path)
        d = os.open(path.parent, os.O_DIRECTORY)
        try:
            os.fsync(d)
        finally:
            os.close(d)
    finally:
        if os.path.exists(temp):
            os.unlink(temp)


class SafeRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        validate_url(newurl)
        return super().redirect_request(req, fp, code, msg, headers, newurl)


def validate_url(url):
    parsed = urllib.parse.urlsplit(url)
    if parsed.scheme != 'https' or parsed.hostname not in ALLOWED_HOSTS or parsed.username or parsed.password or parsed.port not in (None, 443):
        raise RuntimeError('release_url_not_allowed')


def download(url, path, expected):
    validate_url(url)
    opener = urllib.request.build_opener(SafeRedirect())
    size = 0
    h = hashlib.sha256()
    with opener.open(url, timeout=30) as source, open(path, 'wb') as target:
        while True:
            block = source.read(1048576)
            if not block:
                break
            size += len(block)
            if size > MAX_ARCHIVE:
                raise RuntimeError('release_asset_too_large')
            h.update(block)
            target.write(block)
    if h.hexdigest() != expected:
        raise RuntimeError('release_checksum_mismatch')


def environment(node):
    # Deliberately support a narrow, inspectable systemd configuration. Do not
    # substitute the SSH worker's environment for the application's environment.
    forbidden = ('ExecStartPre', 'ExecStartPost', 'ExecStop', 'ExecStopPost', 'ExecCondition', 'PassEnvironment',
                 'UnsetEnvironment', 'PAMName', 'RootDirectory', 'RootImage',
                 'BindPaths', 'BindReadOnlyPaths', 'TemporaryFileSystem',
                 'InaccessiblePaths', 'ExtensionImages', 'ExtensionDirectories', 'MountImages')
    required = ('MainPID', 'Environment', 'EnvironmentFiles', 'ExecStart',
                'ExecStartEx', 'NeedDaemonReload', 'PrivateNetwork',
                'NetworkNamespacePath', 'JoinsNamespaceOf', *forbidden)
    command = ['systemctl', 'show', '--all', node['service']]
    for name in required:
        command += ['-p', name]
    output = run(command).stdout
    props = dict(line.split('=', 1) for line in output.splitlines() if '=' in line)
    # Newer systemd (255+) omits unset properties from `systemctl show`
    # entirely instead of printing them empty. An absent forbidden property
    # is therefore an unset one; a present non-empty value still fails below.
    for name in forbidden:
        props.setdefault(name, '')
    if any(name not in props for name in required) or props['NeedDaemonReload'] != 'no' or any(props[name] for name in forbidden):
        raise RuntimeError('unsupported_service_configuration')
    if props['PrivateNetwork'] != 'no' or props['NetworkNamespacePath'] or props['JoinsNamespaceOf']:
        raise RuntimeError('unsupported_service_network_namespace')
    binary = node['binary_path']
    if not re.fullmatch(r'/[A-Za-z0-9_./-]+', binary):
        raise RuntimeError('unsupported_service_exec_start')
    # No shell, wrapper, flags, extra commands or arguments that can select a
    # different config. ExecStartEx also exposes command-prefix execution flags.
    for name, flags in (('ExecStart', 'ignore_errors=no'), ('ExecStartEx', 'flags=')):
        pattern = r'\{ path=' + re.escape(binary) + r' ; argv\[\]=' + re.escape(binary) + r' ; ' + flags + r' ; [^{}]*\}'
        if not re.fullmatch(pattern, props[name]):
            raise RuntimeError('unsupported_service_exec_start')
    files = props['EnvironmentFiles']
    paths = re.findall(r'(/[A-Za-z0-9_./-]+) \(ignore_errors=no\)', files)
    if ' '.join(p + ' (ignore_errors=no)' for p in paths) != files or paths != node.get('env_files', []):
        raise RuntimeError('service_environment_files_mismatch')
    try:
        assignments = shlex.split(props['Environment'])
    except ValueError:
        raise RuntimeError('unsupported_service_environment') from None
    # Escapes/specifiers and multiline shell-style files require systemd parsing;
    # refuse them rather than approximating their effective values.
    if any(c in props['Environment'] for c in ('\\', '%', '\n', '\r')):
        raise RuntimeError('unsupported_service_environment')
    for filename in paths:
        for line in Path(filename).read_text().splitlines():
            line = line.strip()
            if line and not line.startswith('#'):
                if not re.fullmatch(r'[A-Z_][A-Z0-9_]*=[A-Za-z0-9_./:@,+%=?-]*', line):
                    raise RuntimeError('unsupported_service_environment_file')
                assignments.append(line)
    declared = {}
    for assignment in assignments:
        key, sep, value = assignment.partition('=')
        if not sep or not re.fullmatch(r'[A-Z_][A-Z0-9_]*', key):
            raise RuntimeError('unsupported_service_environment')
        declared[key] = value
    # Defaults changed in the manager since the process started must not add an
    # undeclared database/config override on the next service start.
    manager = run(['systemctl', 'show-environment']).stdout
    for line in manager.splitlines():
        key = line.partition('=')[0]
        if (key.startswith('DATABASE_') or key in ('CONFIG_FILE', 'DATA_DIR')) and key not in declared:
            raise RuntimeError('service_environment_mismatch')
    pid = props['MainPID']
    if not pid.isdigit() or pid == '0':
        raise RuntimeError('service_environment_unavailable')
    verify_network_namespace(pid)
    try:
        env = dict(entry.split('=', 1) for entry in Path('/proc/'+pid+'/environ').read_bytes().decode().split('\0') if entry)
        argv = Path('/proc/'+pid+'/cmdline').read_bytes().split(b'\0')
    except (OSError, ValueError, UnicodeError):
        raise RuntimeError('service_environment_unavailable') from None
    if argv != [os.fsencode(binary), b'']:
        raise RuntimeError('unsupported_running_command')
    # Only explicitly declared database configuration is supported. This rejects
    # manager-inherited DATABASE_* overrides as well as files edited since start.
    relevant = {k for k in env.keys() | declared.keys() if k.startswith('DATABASE_') or k in ('CONFIG_FILE', 'DATA_DIR')}
    if any(env.get(k) != declared.get(k) for k in relevant):
        raise RuntimeError('service_environment_mismatch')
    if env.get('DATA_DIR') != node['data_dir'] or (env.get('CONFIG_FILE') or str(Path(node['data_dir'])/'config.yaml')) != node['config_path']:
        raise RuntimeError('service_config_paths_mismatch')
    return env


def verify_network_namespace(pid):
    # Checking env/argv cannot distinguish localhost databases in different netns.
    # Require the worker, system manager and live service to share one namespace;
    # unknown or inaccessible namespace identity is an upgrade refusal.
    try:
        worker = os.stat('/proc/self/ns/net')
        for path in ('/proc/1/ns/net', '/proc/'+pid+'/ns/net'):
            service = os.stat(path)
            if (service.st_dev, service.st_ino) != (worker.st_dev, worker.st_ino):
                raise RuntimeError('service_network_namespace_mismatch')
    except OSError:
        raise RuntimeError('service_network_namespace_unverified') from None


def configuration_guard(node, env):
    # Persist only a digest on the node, never the environment or credentials.
    h = hashlib.sha256(json.dumps(env, sort_keys=True).encode())
    h.update(Path(node['config_path']).read_bytes())
    return h.hexdigest()


def artifact_folder(node, task_id):
    root = Path(node.get('artifact_dir', '/var/lib/sub2api-lb-artifacts'))
    # Check each ancestor so an application user cannot rename our private root.
    for parent in reversed([root, *root.parents]):
        if parent.is_symlink():
            raise RuntimeError('unsafe_artifact_directory')
        if parent.exists():
            st = parent.stat()
            if st.st_uid != os.geteuid() or st.st_mode & 0o022:
                raise RuntimeError('unsafe_artifact_directory')
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    if root.stat().st_dev != Path(node['binary_path']).parent.stat().st_dev:
        raise RuntimeError('artifact_directory_requires_same_filesystem')
    # Service-qualified directories avoid collisions for sites on one host.
    return root / (node['service'] + '-' + task_id)


def stage(node, release, task_id, recovery):
    target = Path(node['binary_path'])
    folder = artifact_folder(node, task_id)
    folder.mkdir(mode=0o700, exist_ok=True)
    if folder.is_symlink() or folder.stat().st_uid != os.geteuid() or folder.stat().st_mode & 0o077:
        raise RuntimeError('unsafe_staging_directory')
    asset = release['asset']
    archive, binary = folder/'archive.tar.gz', folder/'sub2api'
    fs = os.statvfs(folder)
    if fs.f_bavail*fs.f_frsize < 1200*1024*1024:
        raise RuntimeError('insufficient_stage_disk_space')
    download(asset['url'], archive, asset['sha256'])
    with tarfile.open(archive) as t:
        entries = [m for m in t.getmembers() if m.isfile() and m.name == 'sub2api']
        if len(entries) != 1 or entries[0].size > MAX_ARCHIVE:
            raise RuntimeError('unexpected_archive_layout')
        with t.extractfile(entries[0]) as src, open(binary, 'wb') as dst:
            while block := src.read(1048576):
                dst.write(block)
    os.chmod(binary, 0o755)
    new = identity(binary)
    if new['version'] != release['version'] or new['commit'] != release['commit']:
        raise RuntimeError('release_identity_mismatch')
    # Do not initiate schema changes while old nodes still serve traffic.
    # This reuses the application's read-only migration validator.
    env = environment(node)
    guard = configuration_guard(node, env)
    check = run([str(binary), '-check-migrations'], timeout=120, env=env, check=False)
    if check.returncode:
        raise RuntimeError('schema_not_ready_for_rolling_upgrade')
    capability = run([str(binary), '-lb-capabilities'], timeout=10, check=False)
    try:
        supported = json.loads(capability.stdout)
    except ValueError:
        raise RuntimeError('target_missing_traffic_control') from None
    if capability.returncode or supported.get('maintenance_protocol') != 1 or supported.get('commit') != release['commit']:
        raise RuntimeError('target_missing_traffic_control')
    old = identity(target, node)
    old['binary_sha256'] = digest(target)
    if recovery['version'] != old['version'] or recovery['commit'] != old['commit']:
        raise RuntimeError('recovery_release_identity_mismatch')
    download(recovery['asset']['url'], archive, recovery['asset']['sha256'])
    with tarfile.open(archive) as t:
        member = t.getmember('sub2api')
        if not member.isfile() or member.size > MAX_ARCHIVE:
            raise RuntimeError('unexpected_recovery_archive')
        with t.extractfile(member) as src, open(folder/'recovery', 'wb') as dst:
            while block := src.read(1048576):
                dst.write(block)
    os.chmod(folder/'recovery', 0o755)
    if digest(folder/'recovery') != old['binary_sha256']:
        raise RuntimeError('recovery_binary_checksum_mismatch')
    meta = {'old': old, 'release': release, 'binary_sha256': digest(binary)}
    atomic_write(folder/'metadata.json', json.dumps(meta).encode())
    atomic_write(folder/'config-guard', guard.encode())
    archive.unlink()
    return meta


def change_pin(node, before, after):
    if not node.get('migration_manifest'):
        return
    path = Path(node['migration_manifest'])
    original = path.read_bytes()
    data = json.loads(original)
    if data.get('binary_sha256') != before:
        raise RuntimeError('migration_pin_changed')
    data['binary_sha256'] = after
    st = path.stat()
    atomic_write(path, (json.dumps(data, indent=2)+'\n').encode(), st.st_mode & 0o777)
    os.chown(path, st.st_uid, st.st_gid)


def install(node, task_id, force=False):
    folder = artifact_folder(node, task_id)
    meta = json.loads((folder/'metadata.json').read_text())
    target, staged = Path(node['binary_path']), folder/'sub2api'
    if digest(target) != meta['old']['binary_sha256'] or digest(staged) != meta['binary_sha256']:
        raise RuntimeError('binary_changed_after_preflight')
    env = environment(node)
    guard = (folder/'config-guard').read_text()
    if configuration_guard(node, env) != guard:
        raise RuntimeError('service_configuration_changed_after_preflight')
    check = run([str(staged), '-check-migrations'], timeout=120, env=env, check=False)
    if check.returncode:
        raise RuntimeError('schema_not_ready_for_rolling_upgrade')
    if configuration_guard(node, environment(node)) != guard:
        raise RuntimeError('service_configuration_changed_after_preflight')
    status = probe(node)
    if not status.get('health') or not status.get('traffic_control') or (status.get('active_requests') != 0 and not force) or status.get('maintenance') is not True:
        raise RuntimeError('node_not_drained')
    stat = target.stat()
    # Preserve service ownership. The controller survives the application stop.
    os.chown(staged, stat.st_uid, stat.st_gid)
    os.chmod(staged, stat.st_mode & 0o777)
    run(['systemctl', 'stop', node['service']], timeout=360)
    if unit(node).get('MainPID') != '0':
        raise RuntimeError('old_process_still_running')
    change_pin(node, meta['old']['binary_sha256'], meta['binary_sha256'])
    os.replace(staged, target)
    run(['systemctl', 'reset-failed', node['service']])
    run(['systemctl', 'start', node['service']], timeout=120)
    deadline = time.monotonic() + 90
    while time.monotonic() < deadline:
        p = unit(node).get('MainPID', '0')
        if p != '0' and probe(node)['health'] and digest('/proc/'+p+'/exe') == meta['binary_sha256']:
            return {'version': meta['release']['version'], 'commit': meta['release']['commit'], 'binary_sha256': meta['binary_sha256']}
        time.sleep(2)
    raise RuntimeError('upgrade_startup_unhealthy')


def recover(node, task_id):
    folder = artifact_folder(node, task_id)
    meta = json.loads((folder/'metadata.json').read_text())
    target, recovery = Path(node['binary_path']), folder/'recovery'
    if digest(target) not in (meta['old']['binary_sha256'], meta['binary_sha256']):
        raise RuntimeError('concurrent_binary_change_recovery_refused')
    if digest(recovery) != meta['old']['binary_sha256']:
        raise RuntimeError('recovery_binary_checksum_mismatch')
    check = run([str(recovery), '-check-migrations'], timeout=120, env=environment(node), check=False)
    if check.returncode:
        raise RuntimeError('schema_not_compatible_with_recovery')
    # Resume may already have admitted new streams. Every recovery establishes
    # maintenance again; an unconfirmed probe or timeout leaves artifacts intact.
    maintenance(node, True)
    deadline = time.monotonic() + node.get('drain_timeout_seconds', 300)
    while True:
        status = probe(node)
        if status.get('health') and status.get('traffic_control') and status.get('maintenance') is True and status.get('active_requests') == 0:
            break
        if time.monotonic() >= deadline:
            raise RuntimeError('recovery_drain_timeout_no_force_kill')
        time.sleep(2)
    run(['systemctl', 'stop', node['service']], timeout=360)
    if unit(node).get('MainPID') != '0':
        raise RuntimeError('old_process_still_running')
    if node.get('migration_manifest'):
        data = json.loads(Path(node['migration_manifest']).read_text())
        if data.get('binary_sha256') == meta['binary_sha256']:
            change_pin(node, meta['binary_sha256'], meta['old']['binary_sha256'])
        elif data.get('binary_sha256') != meta['old']['binary_sha256']:
            raise RuntimeError('migration_pin_changed')
    st = target.stat()
    os.chown(recovery, st.st_uid, st.st_gid)
    os.chmod(recovery, st.st_mode & 0o777)
    os.replace(recovery, target)
    run(['systemctl', 'reset-failed', node['service']])
    run(['systemctl', 'start', node['service']], timeout=120)
    deadline = time.monotonic() + 90
    while time.monotonic() < deadline:
        pid = unit(node).get('MainPID', '0')
        if pid != '0' and probe(node)['health'] and digest('/proc/'+pid+'/exe') == meta['old']['binary_sha256']:
            return {'recovered': True, **meta['old']}
        time.sleep(2)
    raise RuntimeError('recovery_startup_unhealthy')


def cleanup(node, task_id):
    folder = artifact_folder(node, task_id)
    if folder.exists():
        if folder.is_symlink() or folder.stat().st_uid != os.geteuid():
            raise RuntimeError('unsafe_staging_directory')
        shutil.rmtree(folder)
    return {'cleaned': True}


def execute(node, action, args):
    lock = None
    if action != 'snapshot':
        lock = open('/run/lock/sub2api-lb-'+node['service']+'.lock', 'w')
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    if action == 'cleanup':
        return cleanup(node, args['task_id'])
    if action == 'snapshot':
        return snapshot(node)
    if action in ('drain', 'resume'):
        return maintenance(node, action == 'drain')
    if action == 'stage':
        return stage(node, args['release'], args['task_id'], args['recovery'])
    if action == 'recover':
        return recover(node, args['task_id'])
    if action == 'install':
        return install(node, args['task_id'], force=args.get('force') is True)
    raise RuntimeError('unknown_action')


if __name__ == '__main__':
    # Controller prepends SPEC as JSON decoded source; it never changes this code.
    try:
        result = execute(SPEC['node'], SPEC['action'], SPEC.get('args', {}))
        print(json.dumps({'ok': True, 'result': result}))
    except Exception as exc:
        # Fixed errors only. DB, network and command exceptions may contain secrets.
        msg = str(exc) if type(exc) is RuntimeError and re.fullmatch('[a-z_]+(:[a-z0-9_-]+)?', str(exc)) else type(exc).__name__
        print(json.dumps({'ok': False, 'error': msg}))
