#!/usr/bin/env python3
"""Current-site management controller; survives application restarts.

One root-owned inventory, one local Unix socket, durable SQLite task receipts.
No public listener and no UI-supplied host, command, filesystem or download URL.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
import hashlib
import fcntl
from http.server import BaseHTTPRequestHandler
import ipaddress
import json
import os
from pathlib import Path
import re
import socketserver
import sqlite3
import subprocess
import threading
import time
import urllib.request
import urllib.parse
import uuid

import node as worker

TERMINAL = {'complete', 'failed', 'cancelled', 'interrupted'}
UNKNOWN_RESULTS = {'node_command_result_unknown', 'node_transport_failed', 'invalid_node_response', 'TimeoutExpired', 'traffic_state_unconfirmed'}


def inventory(path):
    st = path.stat()
    if st.st_uid != os.geteuid() or st.st_mode & 0o022:
        raise ValueError('inventory must be owned by controller user and not group/world writable')
    cfg = json.loads(path.read_text())
    if not re.fullmatch('[a-z0-9_-]{1,64}', cfg['site_id']):
        raise ValueError('invalid site identity')
    if not 1 <= len(cfg['nodes']) <= 32:
        raise ValueError('inventory requires 1–32 nodes')
    seen = set()
    for n in cfg['nodes']:
        if not re.fullmatch('[a-z0-9_-]{1,64}', n['id']) or n['id'] in seen:
            raise ValueError('duplicate or invalid node ID')
        seen.add(n['id'])
        if n['role'] not in ('full', 'gateway') or not re.fullmatch('[a-zA-Z0-9_.-]+\.service', n['service']):
            raise ValueError('invalid role or service')
        if not re.fullmatch('[a-zA-Z0-9_@.:-]+', n['ssh']) or n['ssh'].startswith('-'):
            raise ValueError('invalid SSH destination')
        if n.get('artifact_dir') and not Path(n['artifact_dir']).is_absolute():
            raise ValueError('artifact directory must be absolute')
        for field in ('binary_path', 'config_path', 'data_dir'):
            if not Path(n[field]).is_absolute():
                raise ValueError('node paths must be absolute')
        if n.get('migration_manifest') and not Path(n['migration_manifest']).is_absolute():
            raise ValueError('manifest path must be absolute')
        if n.get('arch', 'amd64') not in ('amd64', 'arm64'):
            raise ValueError('unsupported node architecture')
        if any(not Path(p).is_absolute() for p in n.get('env_files', [])):
            raise ValueError('environment paths must be absolute')
        parsed = urllib.parse.urlsplit(n['health_url'])
        ipaddress.ip_address(parsed.hostname)
        if parsed.scheme != 'http' or not parsed.port or parsed.path or parsed.username or parsed.password or parsed.query or parsed.fragment:
            raise ValueError('health URL requires a literal IP and port')
        for peer in n.get('peers', []):
            ipaddress.ip_address(peer['ip'])
            if not 1 <= peer['port'] <= 65535:
                raise ValueError('invalid peer port')
    if len({n.get('database_scope', cfg['site_id']) for n in cfg['nodes']}) != 1:
        raise ValueError('one controller must only manage one site database scope')
    if type(cfg.get('drain_timeout_seconds', 300)) is not int or not 10 <= cfg.get('drain_timeout_seconds', 300) <= 3600:
        raise ValueError('invalid drain timeout')
    if cfg.get('ssh_config') and not Path(cfg['ssh_config']).is_absolute():
        raise ValueError('SSH config must be absolute')
    if cfg.get('worker_transport', 'legacy') not in ('legacy', 'bundled'):
        raise ValueError('invalid_worker_transport')
    edges = cfg.get('ingress_nodes', list(seen))
    if not isinstance(edges,list) or not edges or len(set(edges)) != len(edges) or not set(edges) <= seen:
        raise ValueError('invalid_ingress_nodes')
    for n in cfg['nodes']:
        if 'nginx_pool_file' in n and not re.fullmatch(r'[A-Za-z0-9_-]+\.conf', n['nginx_pool_file']):
            raise ValueError('invalid_ingress_file')
    return cfg


def github(path):
    req = urllib.request.Request(worker.OLD_REPO+path, headers={'Accept': 'application/vnd.github+json', 'User-Agent': 'sub2api-lb-controller'})
    with urllib.request.urlopen(req, timeout=12) as r:
        return json.loads(r.read(2*1024*1024))


def release(version):
    if not re.fullmatch('[0-9]+\.[0-9]+\.[0-9]+', version):
        raise ValueError('stable_release_required')
    data = github('/releases/tags/v'+version)
    if data['draft'] or data['prerelease']:
        raise ValueError('stable_release_required')
    ref = github('/git/ref/tags/v'+version)['object']
    if ref['type'] == 'tag':
        ref = github('/git/tags/'+ref['sha'])['object']
    if ref['type'] != 'commit' or not re.fullmatch('[a-f0-9]{40}', ref['sha']):
        raise ValueError('invalid_release_commit')
    assets = {}
    for a in data['assets']:
        if re.fullmatch('sub2api_'+re.escape(version)+'_linux_(amd64|arm64)\.tar\.gz', a['name']):
            value = a.get('digest', '')
            if not re.fullmatch('sha256:[a-f0-9]{64}', value):
                raise ValueError('release_digest_missing')
            worker.validate_url(a['browser_download_url'])
            assets['arm64' if '_arm64.' in a['name'] else 'amd64'] = {'url': a['browser_download_url'], 'sha256': value[7:]}
    return {'version': version, 'commit': ref['sha'], 'assets': assets}


class Controller:
    def __init__(self, cfg, state_dir):
        self.cfg = cfg
        self.nodes = {n['id']: n for n in cfg['nodes']}
        self.state_dir = Path(state_dir)
        self.state_dir.mkdir(mode=0o700, parents=True, exist_ok=True)
        self.db = sqlite3.connect(self.state_dir/'tasks.sqlite', check_same_thread=False)
        self.db.execute('PRAGMA journal_mode=WAL')
        self.db.execute('CREATE TABLE IF NOT EXISTS tasks(id TEXT PRIMARY KEY, fingerprint TEXT NOT NULL, payload TEXT NOT NULL)')
        self.db.commit()
        self.lock = threading.RLock()
        self.refresh_lock = threading.Lock()
        self.reconcile_lock = threading.Lock()
        self.shutdown = threading.Event()
        self.cache = {}
        self.history = []
        self.release_cache = {}
        self.edges = list(cfg.get('ingress_nodes', self.nodes))
        self.bundle = self.bundle_info()
        for t in self.tasks(limit=None):
            if t['state'] == 'restarting_controller':
                t['state'] = 'complete' if self.bundle.get('commit') == t.get('target_commit') else 'failed'
                if t['state'] == 'failed':
                    t['error'] = 'worker_restart_unconfirmed'
                self.save(t)
                continue
            if t['state'] not in TERMINAL or 'pending_mutation' in t:
                t['state'] = 'interrupted'
                t['error'] = 'controller_restarted_inspect_nodes_before_retry'
                if 'pending_mutation' in t:
                    t['recovery'] = 'manual_recovery_required'
                self.save(t)

    @staticmethod
    def bundle_info():
        manifest = Path(__file__).with_name('bundle.json')
        return json.loads(manifest.read_text()) if manifest.is_file() else {}

    def routing_plan(self):
        path = self.state_dir/'ingress.json'
        return json.loads(path.read_text()) if path.is_file() else {}

    def routing_available(self):
        plan = self.routing_plan()
        if not plan:
            return self.cfg.get('readiness_lb_confirmed') is True
        return (set(plan) == set(self.edges) and all(
            self.cache.get(e, {}).get('ingress', {}).get('fingerprint') == plan[e]
            and time.time()-self.cache[e].get('sampled_at', 0) <= 60 for e in self.edges))

    def instances(self):
        ids = {}
        for n in self.nodes:
            info = self.remote(n, 'snapshot')
            token = info.get('instance')
            if info.get('health') and isinstance(token,str) and re.fullmatch('[a-f0-9]{32}', token):
                ids[n] = token
        return ids

    def change_routes(self, task, target, withdraw):
        plan = self.routing_plan()
        if not plan:
            return
        if set(plan) != set(self.edges):
            raise RuntimeError('ingress_configuration_changed')
        ids = self.instances()
        for edge, fingerprint in plan.items():
            self.mutate(task, edge, 'route_off' if withdraw else 'route_on',
                        {'target':target, 'instances':ids, 'fingerprint':fingerprint})

    def resume_node(self, task, node):
        self.mutate(task, node, 'resume')
        if task['kind'] != 'force_upgrade':
            self.change_routes(task, node, False)

    def schema_task(self, task):
        self.prepare_schema(task)
        if task['state'] != 'cancelled':
            task['state'] = 'complete'

    def prepare_schema(self, task):
        upgrade = task['kind'] in ('upgrade', 'force_upgrade')
        if upgrade and (self.cfg.get('worker_transport') != 'bundled' or not self.bundle):
            return
        args = {'version': task['version']}
        full = [n for n in self.nodes if self.nodes[n]['role'] == 'full']
        plan = None
        for node_id in self.nodes:
            if self.cancelled(task):
                task['state'] = 'cancelled'
                return
            self.step(task, node_id, 'checking_schema')
            observed = self.remote(node_id, 'schema_preview', args)
            if upgrade and observed['commit'] != task['target_commit']:
                raise RuntimeError('schema_preview_changed')
            current = {k: observed[k] for k in ('fingerprint', 'commit', 'database', 'pending')}
            if plan is not None and current != plan:
                raise RuntimeError('nodes_do_not_share_schema')
            plan = current
        task['schema_plan'] = plan
        self.save(task)
        if task['kind'] == 'schema_preview':
            return
        if len(full) != 1:
            raise RuntimeError('one_full_node_required')
        if upgrade and not plan['pending']:
            return
        if task['kind'] == 'schema_apply':
            if task.get('apply_migrations') is not True:
                raise RuntimeError('schema_write_not_authorized')
            if self.cfg.get('migration_write_enabled') is not True:
                raise RuntimeError('schema_write_not_authorized')
        if upgrade and not task.get('migration_upgrade_in_progress'):
            raise RuntimeError('pending_release_migrations')
        if 'preview_id' in task:
            prior = self.task(task['preview_id'])
            if (not prior or prior['kind'] != 'schema_preview' or prior['state'] != 'complete' or
                    set(prior['node_ids']) != set(self.nodes) or prior.get('schema_plan') != plan):
                raise RuntimeError('schema_preview_changed')
        self.step(task, full[0], 'applying_schema')
        if self.cancelled(task):
            task['state'] = 'cancelled'
            return
        # A subset rollout may still change the shared schema on an unselected
        # primary. Keep all-node reconciliation active until every guard agrees.
        task['schema_in_progress'] = True
        applied = self.mutate(task, full[0], 'schema_apply', {**args, 'fingerprint': plan['fingerprint']})
        if (applied.get('pending') or applied.get('fingerprint') != plan['fingerprint'] or
                applied.get('commit') != plan['commit'] or applied.get('database') != plan['database'] or
                applied.get('applied') != plan['pending']):
            raise RuntimeError('migration_apply_failed_check_history')
        self.verify_schema_result(plan, applied)
        for node_id in self.nodes:
            self.step(task, node_id, 'verifying_schema')
            result = self.mutate(task, node_id, 'schema_verify', {**args, 'database': plan['database']})
            self.verify_schema_result(plan, result)
        task.pop('schema_in_progress')
        task['schema_plan'] = {**plan, 'applied': plan['pending'], 'pending': []}
        self.save(task)

    @staticmethod
    def verify_schema_result(plan, result):
        if (result.get('commit') != plan['commit'] or result.get('database') != plan['database'] or
                result.get('pending') != [] or (result.get('replica') is not None and result.get('replica') is not False)):
            raise RuntimeError('schema_preview_changed')

    def preview_upgrade_schema(self, task, plan):
        current = None
        for node_id in self.nodes:
            if self.cancelled(task):
                task['state'] = 'cancelled'
                return None
            self.step(task, node_id, 'checking_schema')
            observed = self.remote(node_id, 'schema_preview', {'version': task['version']})
            value = {key: observed[key] for key in ('fingerprint', 'commit', 'database', 'pending')}
            if observed['replica'] and observed['pending']:
                raise RuntimeError('schema_preview_changed')
            if current is not None and current != value:
                raise RuntimeError('nodes_do_not_share_schema')
            current = value
        return current

    def auto_migration_enabled(self):
        # Site config is the standing authorization: with bundled workers and
        # migration_write_enabled, an upgrade task that carries no explicit
        # preview/apply opt-in previews inline and applies pending release
        # migrations itself. Without the flag nothing here writes the schema.
        return (self.cfg.get('worker_transport') == 'bundled' and bool(self.bundle) and
                self.cfg.get('migration_write_enabled') is True)

    def commit_migrations(self, task):
        plan = task.get('migration_upgrade_plan')
        if not plan:
            raise RuntimeError('schema_preview_changed')
        if not task.get('auto_apply_migrations'):
            preview = self.task(task.get('preview_id', ''))
            if (not preview or preview['kind'] != 'schema_preview' or
                    preview['state'] != 'complete' or preview.get('schema_plan') != plan or
                    set(preview['node_ids']) != set(self.nodes)):
                raise RuntimeError('schema_preview_changed')
        if self.cfg.get('migration_write_enabled') is not True:
            raise RuntimeError('schema_write_not_authorized')
        observed_plan = self.preview_upgrade_schema(task, plan)
        if observed_plan != plan:
            raise RuntimeError('schema_preview_changed')
        full = [n for n in self.nodes if self.nodes[n]['role'] == 'full']
        if len(full) != 1:
            raise RuntimeError('one_full_node_required')
        self.step(task, full[0], 'applying_schema')
        if self.cancelled(task):
            task['state'] = 'cancelled'
            return False
        result = self.mutate(task, full[0], 'schema_apply',
                             {'version': task['version'], 'fingerprint': plan['fingerprint']})
        if (result.get('pending') or result.get('commit') != plan['commit'] or
                result.get('database') != plan['database'] or result.get('applied') != plan['pending']):
            raise RuntimeError('migration_apply_failed_check_history')
        task['migration_upgrade_in_progress'] = True
        task['migration_applied_primary'] = full[0]
        for node_id in self.nodes:
            observed = self.remote(node_id, 'schema_preview', {'version': task['version']})
            if (observed['commit'] != plan['commit'] or observed['database'] != plan['database'] or
                    observed['pending']):
                raise RuntimeError('migration_apply_failed_check_history')
            self.step(task, node_id, 'verifying_schema')
            result = self.mutate(task, node_id, 'schema_verify',
                                 {'version': task['version'], 'database': plan['database']})
            self.verify_schema_result(plan, result)
        task['schema_plan'] = {**plan, 'applied': plan['pending'], 'pending': []}
        task.pop('migration_upgrade_in_progress', None)
        task.pop('migration_applied_primary', None)
        task['apply_migrations'] = False
        self.save(task)
        return True

    def setup_task(self, task):
        if set(task['node_ids']) != set(self.nodes):
            raise RuntimeError('all_enrolled_nodes_required')
        if task['kind'] in ('schema_preview','schema_apply'):
            self.schema_task(task)
            return
        if task['kind'] == 'check_ingress':
            ids = self.instances()
            if len(ids) < 2 or len(set(ids.values())) != len(ids):
                raise RuntimeError('ingress_node_identity_unavailable')
            plan = {}
            for edge in self.edges:
                if self.cancelled(task):
                    task['state'] = 'cancelled'; return
                self.step(task, edge, 'checking_ingress')
                result = self.mutate(task, edge, 'check_ingress', {'instances':ids})
                if not result.get('configured') or len(result.get('members', [])) < 2 or not set(result['members']) <= set(ids):
                    raise RuntimeError('ingress_pool_not_identified')
                plan[edge] = result['fingerprint']
            worker.atomic_write(self.state_dir/'ingress.json', json.dumps(plan).encode())
            task['state'] = 'complete'
            return

        from bootstrap import select, site_root
        target = release(task['version'])
        task['target_commit'] = target['commit']
        for n in sorted(self.nodes,key=lambda n:self.nodes[n]['role']=='full'):
            if self.cancelled(task):
                task['state'] = 'cancelled'; return
            self.step(task,n,'syncing_worker')
            result = self.mutate(task,n,'sync_workers',{'version':task['version']})
            observed = self.remote(n,'snapshot')
            if result.get('commit') != target['commit'] or observed.get('worker_commit') != target['commit']:
                raise RuntimeError('worker_sync_unconfirmed')
        if self.bundle.get('commit') == target['commit']:
            task['state'] = 'complete'
            return
        import platform
        arch = {'x86_64':'amd64','aarch64':'arm64'}.get(platform.machine())
        if not arch:
            raise RuntimeError('unsupported_controller_arch')
        result = select(site_root(self.cfg['site_id']), 'controller', task['version'], arch)
        if result['commit'] != target['commit']:
            raise RuntimeError('worker_sync_unconfirmed')
        task['state']='restarting_controller'
        self.save(task)
        # systemd restarts the fixed launcher. Its new process validates this exact receipt.
        os._exit(75)

    def tasks(self, limit=100):
        with self.lock:
            query = 'SELECT payload FROM tasks ORDER BY rowid DESC'
            rows = self.db.execute(query if limit is None else query+' LIMIT ?', () if limit is None else (limit,))
            return [json.loads(r[0]) for r in rows]

    def task(self, task_id):
        with self.lock:
            row = self.db.execute('SELECT payload FROM tasks WHERE id=?', (task_id,)).fetchone()
            return json.loads(row[0]) if row else None

    def save(self, task):
        task['updated_at'] = time.time()
        with self.lock:
            previous = self.db.execute('SELECT payload FROM tasks WHERE id=?', (task['id'],)).fetchone()
            if previous:
                saved = json.loads(previous[0])
                task['cancel_requested'] = task.get('cancel_requested', False) or saved.get('cancel_requested', False)
            self.db.execute('UPDATE tasks SET payload=? WHERE id=?', (json.dumps(task), task['id']))
            self.db.commit()

    def remote(self, node_id, action, args=None):
        n = self.nodes[node_id]
        spec = {'node': {**n, 'drain_timeout_seconds': self.cfg.get('drain_timeout_seconds', 300)}, 'action': action, 'args': args or {}}
        if self.cfg.get('worker_transport') == 'bundled':
            script = json.dumps(spec)+'\n'
            remote_command = f"/usr/bin/python3 /usr/local/lib/sub2api-lb/{self.cfg['site_id']}/bootstrap.py node {self.cfg['site_id']}"
        else:
            script = 'SPEC = '+repr(spec)+'\n'+Path(__file__).with_name('node.py').read_text()
            remote_command = 'sudo -n python3 -' if n.get('sudo', True) else 'python3 -'
        cmd = ['ssh', '-o', 'BatchMode=yes', '-o', 'StrictHostKeyChecking=yes', '-o', 'ConnectTimeout=8']
        if self.cfg.get('ssh_config'):
            cmd += ['-F', self.cfg['ssh_config']]
        cmd += ['--', n['ssh'], remote_command]
        start = time.monotonic()
        timeout = 650 if action in ('stage', 'install', 'recover', 'sync_workers', 'check_ingress', 'route_off', 'route_on','schema_preview','schema_apply','schema_verify') else 35
        if action == 'recover':
            timeout += self.cfg.get('drain_timeout_seconds', 300)
        try:
            p = subprocess.run(cmd, input=script, text=True, capture_output=True, timeout=timeout)
        except subprocess.TimeoutExpired:
            raise RuntimeError('node_command_result_unknown') from None
        if p.returncode:
            raise RuntimeError('node_transport_failed')
        try:
            data = json.loads(p.stdout)
        except (ValueError, TypeError):
            raise RuntimeError('invalid_node_response') from None
        if not data.get('ok'):
            raise RuntimeError(data.get('error', 'node_action_failed'))
        out = data['result']
        out['round_trip_ms'] = round((time.monotonic()-start)*1000, 2)
        return out

    def mutate(self, task, node_id, action, args=None):
        # Persist intent before SSH: a controller crash or lost reply must never
        # silently permit a second mutation or remove recovery artifacts.
        task['pending_mutation'] = {'node_id': node_id, 'action': action}
        self.save(task)
        try:
            result = self.remote(node_id, action, args)
        except Exception as exc:
            if str(exc) in UNKNOWN_RESULTS or not isinstance(exc, (RuntimeError, ValueError)):
                task['recovery'] = 'manual_recovery_required'
                self.save(task)
            else:
                task.pop('pending_mutation', None)
                self.save(task)
            raise
        task.pop('pending_mutation', None)
        self.save(task)
        return result

    def refresh(self):
        if not self.refresh_lock.acquire(blocking=False):
            return
        try:
            def one(n):
                try:
                    return n, self.remote(n, 'snapshot')
                except Exception as e:
                    return n, {'sampled_at': time.time(), 'error': str(e), 'health': False, 'ready': False}
            with ThreadPoolExecutor(max_workers=4) as pool:
                values = dict(pool.map(one, self.nodes))
            with self.lock:
                for nid, value in values.items():
                    previous = self.cache.get(nid, {})
                    elapsed = value.get('sampled_at', 0) - previous.get('sampled_at', 0)
                    if value.get('pid') == previous.get('pid') and elapsed > 0:
                        for src, dst, factor in [('process_cpu_seconds', 'process_cpu_percent', 100), ('rx_bytes', 'receive_bytes_per_second', 1), ('tx_bytes', 'send_bytes_per_second', 1)]:
                            if src in value and src in previous and value[src] >= previous[src]:
                                value[dst] = (value[src] - previous[src]) * factor / elapsed
                self.cache = values
                self.history.append({'at': time.time(), 'nodes': {k: {f: v.get(f) for f in ('ready', 'http_ms', 'active_requests', 'process_memory_bytes')} for k, v in values.items()}})
                self.history = self.history[-120:]
        finally:
            self.refresh_lock.release()

    def state(self):
        with self.lock:
            rows = []
            for n in self.cfg['nodes']:
                sample = self.cache.get(n['id'], {})
                rows.append({k: n[k] for k in ('id', 'name', 'role', 'region') if k in n} | {'telemetry': sample, 'stale': time.time()-sample.get('sampled_at', 0)>60})
            return {'configured': True, 'routing_enabled': self.routing_available(), 'worker_management': self.cfg.get('worker_transport')=='bundled' and bool(self.bundle), 'migration_write_enabled': self.cfg.get('migration_write_enabled') is True, 'controller_version': self.bundle.get('version'), 'managed_ingress': bool(self.routing_plan()), 'site_id': self.cfg['site_id'], 'drain_timeout_seconds': self.cfg.get('drain_timeout_seconds', 300), 'nodes': rows, 'tasks': self.tasks(), 'history': self.history, 'sample_interval_seconds': 15}

    def monitor(self):
        while not self.shutdown.is_set():
            self.refresh()
            self.shutdown.wait(15)

    def submit(self, payload):
        if set(payload) - {'id', 'kind', 'node_ids', 'version', 'preview_id', 'drain_timeout_seconds', 'apply_migrations'}:
            raise ValueError('unexpected_task_fields')
        task_id = str(uuid.UUID(payload['id']))
        if payload['id'] != task_id:
            raise ValueError('canonical_task_id_required')
        if payload['kind'] not in ('drain', 'resume', 'upgrade', 'force_upgrade', 'check_ingress', 'sync_workers', 'schema_preview', 'schema_apply'):
            raise ValueError('invalid_task_kind')
        ids = payload['node_ids']
        if not isinstance(ids, list) or not ids or len(ids)>32 or any(not isinstance(n, str) for n in ids) or len(set(ids))!=len(ids) or any(n not in self.nodes for n in ids):
            raise ValueError('invalid_target_nodes')
        if 'apply_migrations' in payload and (type(payload['apply_migrations']) is not bool or
                payload['kind'] not in ('upgrade', 'schema_apply')):
            raise ValueError('unexpected_task_fields')
        if payload.get('apply_migrations') and (self.cfg.get('worker_transport') != 'bundled' or not self.bundle):
            raise ValueError('worker_enrollment_required')
        if 'drain_timeout_seconds' in payload and (type(payload['drain_timeout_seconds']) is not int or not 10 <= payload['drain_timeout_seconds'] <= 3600):
            raise ValueError('invalid_drain_timeout')
        if (payload['kind'] == 'schema_apply' or payload.get('apply_migrations')) and not payload.get('preview_id'):
            raise ValueError('schema_preview_required')
        if payload['kind'] == 'schema_apply' and not payload.get('apply_migrations'):
            raise ValueError('schema_write_not_authorized')
        if payload.get('apply_migrations') and self.cfg.get('migration_write_enabled') is not True:
            raise ValueError('schema_write_not_authorized')
        if 'drain_timeout_seconds' in payload and payload['kind'] not in ('drain', 'upgrade'):
            raise ValueError('invalid_drain_timeout')
        if payload['kind'] in ('upgrade', 'force_upgrade', 'sync_workers', 'schema_preview', 'schema_apply') and not re.fullmatch('[0-9]+\.[0-9]+\.[0-9]+', payload.get('version', '')):
            raise ValueError('stable_release_required')
        fingerprint = hashlib.sha256(json.dumps(payload, sort_keys=True).encode()).hexdigest()
        with self.lock:
            row = self.db.execute('SELECT fingerprint,payload FROM tasks WHERE id=?', (task_id,)).fetchone()
            if row:
                if row[0] != fingerprint:
                    raise ValueError('task_id_conflict')
                return json.loads(row[1])
            if payload['kind'] in ('drain','upgrade') and not self.routing_available():
                raise ValueError('external_readiness_check_not_confirmed')
            if payload['kind'] in ('check_ingress','sync_workers','schema_preview','schema_apply'):
                if self.cfg.get('worker_transport') != 'bundled' or not self.bundle:
                    raise ValueError('worker_enrollment_required')
                if set(ids) != set(self.nodes):
                    raise ValueError('all_enrolled_nodes_required')
            if payload['kind']=='schema_apply' or payload.get('apply_migrations'):
                preview=self.task(payload.get('preview_id',''))
                if not preview or preview['kind']!='schema_preview' or preview['state']!='complete' or preview.get('version')!=payload['version'] or set(preview['node_ids']) != set(self.nodes):
                    raise ValueError('schema_preview_required')
                if payload.get('apply_migrations') and not preview.get('schema_plan', {}).get('pending'):
                    raise ValueError('schema_preview_changed')
                if (payload['kind'] == 'upgrade' and payload.get('apply_migrations') and
                        set(ids) != set(self.nodes)):
                    raise ValueError('all_enrolled_nodes_required')
                if payload['kind'] == 'schema_apply' and preview.get('schema_plan', {}).get('pending') and not payload.get('apply_migrations'):
                    raise ValueError('schema_write_not_authorized')
            elif 'preview_id' in payload:
                raise ValueError('unexpected_task_fields')
            tasks = self.tasks(limit=None)
            if any('pending_mutation' in t or ((t['state'] == 'interrupted' or t.get('recovery') == 'manual_recovery_required') and not t.get('reconciled_at')) for t in tasks):
                raise ValueError('interrupted_task_requires_reconciliation')
            if any(t['state'] not in TERMINAL for t in tasks):
                raise ValueError('site_task_already_running')
            # Do not let retention hide an unfinished task: submit only one job.
            task = dict(payload, state='queued', steps=[], created_at=time.time(), updated_at=time.time(), cancel_requested=False)
            if task['kind'] in ('drain', 'upgrade'):
                task.setdefault('drain_timeout_seconds', self.cfg.get('drain_timeout_seconds', 300))
            self.db.execute('INSERT INTO tasks VALUES(?,?,?)', (task_id, fingerprint, json.dumps(task)))
            self.db.commit()
        threading.Thread(target=self.perform, args=(task,), daemon=True).start()
        return task

    def cancel(self, task_id):
        with self.lock:
            task = self.task(task_id)
            if task is None:
                raise ValueError('task_not_found')
            if task['state'] not in TERMINAL:
                task['cancel_requested'] = True
                self.save(task)
            return task

    def decide_drain(self, task_id, payload):
        if (set(payload) != {'decision', 'node_id', 'round'} or
                payload['decision'] not in ('continue', 'force', 'abort') or
                type(payload['round']) is not int or payload['round'] < 1):
            raise ValueError('invalid_drain_decision')
        with self.lock:
            task = self.task(task_id)
            if task is None:
                raise ValueError('task_not_found')
            progress = task.get('drain_progress', {})
            if (task['state'] != 'drain_timeout_waiting' or task.get('cancel_requested') or
                    task.get('drain_decision') or progress.get('node_id') != payload['node_id'] or
                    progress.get('round') != payload['round']):
                raise ValueError('drain_decision_not_available')
            if payload['decision'] == 'force' and task['kind'] != 'upgrade':
                raise ValueError('force_upgrade_decision_required')
            if payload['decision'] == 'abort':
                task['cancel_requested'] = True
            else:
                task['drain_decision'] = payload['decision']
            self.save(task)
            return task

    def wait_for_drain(self, task, node_id):
        timeout = task['drain_timeout_seconds']
        started = time.monotonic()
        deadline = started + timeout
        progress = {'node_id': node_id, 'started_at': time.time(), 'round': 1,
                    'timeout_seconds': timeout}
        task['drain_progress'] = progress
        while True:
            info = self.remote(node_id, 'snapshot')
            now = time.monotonic()
            active = info.get('active_requests')
            confirmed = (info.get('health') and info.get('maintenance') is True and
                         info.get('traffic_control') and type(active) is int and active >= 0)
            progress.update(waited_seconds=int(now - started), active_requests=active if confirmed else None,
                            remaining_seconds=max(0, int(deadline - now)))
            # Read operator input and publish the next state under one lock. A
            # snapshot in flight must not overwrite a decision or carry it over.
            with self.lock:
                saved = self.task(task['id'])
                decision = saved.get('drain_decision')
                if saved['cancel_requested']:
                    outcome = 'abort'
                elif confirmed and active == 0:
                    outcome = 'drained'
                elif decision == 'force':
                    if not confirmed:
                        raise RuntimeError('force_maintenance_failed')
                    outcome = 'force'
                else:
                    outcome = None
                    if decision == 'continue':
                        progress['round'] += 1
                        deadline = now + timeout
                        progress['remaining_seconds'] = timeout
                        task['state'] = 'draining'
                    elif now >= deadline:
                        task['state'] = 'drain_timeout_waiting'
                if outcome:
                    task.pop('drain_progress')
                    task['state'] = {'abort': 'restoring', 'force': 'forcing', 'drained': 'drained'}[outcome]
                    task.setdefault('drain_results', []).append({**progress, 'outcome': outcome})
                self.save(task)
            if outcome:
                return outcome
            time.sleep(2)

    def reconcile(self, task_id):
        if not self.reconcile_lock.acquire(blocking=False):
            raise ValueError('reconciliation_in_progress')
        try:
            return self._reconcile(task_id)
        finally:
            self.reconcile_lock.release()

    def _reconcile(self, task_id):
        with self.lock:
            task = self.task(task_id)
            if task is None or task['state'] not in TERMINAL or (task['state'] != 'interrupted' and task.get('recovery') != 'manual_recovery_required' and 'pending_mutation' not in task):
                raise ValueError('only_interrupted_tasks_can_be_reconciled')
        observations = {}
        uncertain = task.get('pending_mutation')
        schema_only = task.get('schema_in_progress') or task['kind'] == 'schema_apply' or task.get('migration_upgrade_in_progress')
        for n in (self.nodes if schema_only else task['node_ids']):
            info = self.remote(n, 'snapshot')
            if (not schema_only and self.routing_plan() and task['kind'] in ('drain','upgrade','resume') and
                info.get('mutation_in_progress') is False and info.get('health') and info.get('maintenance') and
                info.get('database',{}).get('ok') and info.get('redis',{}).get('ok')):
                if task['kind']=='upgrade' and info.get('commit') not in {task.get('target_commit'),task.get('original_commits',{}).get(n)}:
                    raise ValueError('node_requires_manual_recovery_before_reconciliation')
                self.mutate(task,n,'resume')
                info=self.remote(n,'snapshot')
            if info.get('mutation_in_progress') is not False or not info.get('health') or not info.get('ready') or info.get('maintenance') is not False:
                raise ValueError('node_requires_manual_recovery_before_reconciliation')
            observations[n] = {k: info.get(k) for k in ('version', 'commit', 'binary_sha256')}
        if task.get('migration_upgrade_in_progress'):
            primary = task.get('migration_applied_primary')
            primary = primary or next((n for n in self.nodes if self.nodes[n]['role'] == 'full'), None)
            if not primary or observations.get(primary, {}).get('commit') != task.get('original_commits', {}).get(primary):
                raise ValueError('node_requires_manual_recovery_before_reconciliation')
        if task.get('migration_upgrade_in_progress'):
            primary = task.get('migration_applied_primary')
            primary = primary or next((n for n in self.nodes if self.nodes[n]['role'] == 'full'), None)
            if not primary or observations.get(primary, {}).get('commit') != task.get('original_commits', {}).get(primary):
                raise ValueError('node_requires_manual_recovery_before_reconciliation')
        if not schema_only and task['kind'] in ('upgrade','drain','resume') and self.routing_plan():
            for n in task['node_ids']:
                self.change_routes(task,n,False)
        if schema_only and (task.get('schema_plan') or task.get('migration_upgrade_plan')):
            plan = task.get('migration_upgrade_plan') or task['schema_plan']
            args = {'version': task['version']}
            failed = False
            for n in self.nodes:
                observation = self.remote(n, 'schema_preview', args)
                if observation['commit'] != plan['commit'] or observation['database'] != plan['database']:
                    raise ValueError('schema_preview_changed')
                if not observation['pending']:
                    result = self.mutate(task, n, 'schema_verify', {**args, 'database': plan['database']})
                    self.verify_schema_result(plan, result)
                else:
                    failed = True
            if failed:
                raise ValueError('migration_apply_failed_check_history')
            task.pop('schema_in_progress', None)
            task.pop('migration_upgrade_in_progress', None)
            task.pop('migration_applied_primary', None)
            if task['kind'] == 'schema_apply':
                task['schema_plan'] = {**plan, 'applied': plan['pending'], 'pending': []}
            else:
                task['migration_upgrade_applied'] = True
        task['reconciled_at'] = time.time()
        task['observed_after_interruption'] = observations
        if uncertain:
            task['reconciled_mutation'] = uncertain
        task.pop('pending_mutation', None)
        self.save(task)
        return task

    def cancelled(self, task):
        with self.lock:
            saved = self.db.execute('SELECT payload FROM tasks WHERE id=?', (task['id'],)).fetchone()
            task['cancel_requested'] = bool(json.loads(saved[0]).get('cancel_requested'))
            return task['cancel_requested']

    def step(self, task, node, phase):
        self.cancelled(task)
        task['state'] = phase
        task['steps'].append({'node_id': node, 'phase': phase, 'at': time.time()})
        self.save(task)

    def keep_capacity(self, excluded):
        # Live observations, not stale UI state. Never drain the final ready node.
        for n in self.nodes:
            if n not in excluded:
                try:
                    info = self.remote(n, 'snapshot')
                    if info.get('ready') and not info.get('maintenance'):
                        return
                except Exception:
                    continue
        raise RuntimeError('no_other_ready_node')

    def perform(self, task):
        active = None
        install_started = False
        staged = []
        is_upgrade = task['kind'] in ('upgrade', 'force_upgrade')
        force_upgrade = task['kind'] == 'force_upgrade'
        try:
            if task['kind'] in ('check_ingress','sync_workers','schema_preview','schema_apply'):
                self.setup_task(task)
                return
            ids = sorted(task['node_ids'], key=lambda n: self.nodes[n]['role']=='full')
            packages = {}
            task.setdefault('original_commits', {})
            if is_upgrade:
                target = release(task['version'])
                task['target_commit'] = target['commit']
                self.save(task)
                if self.cfg.get('worker_transport') == 'bundled':
                    if task.get('preview_id'):
                        migration_preview = self.task(task['preview_id'])
                        if (not migration_preview or migration_preview['kind'] != 'schema_preview' or
                                migration_preview['state'] != 'complete' or
                                set(migration_preview['node_ids']) != set(self.nodes) or
                                migration_preview.get('version') != task['version']):
                            raise RuntimeError('schema_preview_required')
                        task['schema_plan'] = migration_preview['schema_plan']
                    elif self.auto_migration_enabled() and not task.get('apply_migrations'):
                        plan = self.preview_upgrade_schema(task, None)
                        if plan is None:
                            task['state'] = 'cancelled'
                            return
                        task['schema_plan'] = plan
                        task['auto_apply_migrations'] = True
                        if plan['pending']:
                            # Standing site authorization replaces the per-task
                            # opt-in; commit_migrations still re-previews and
                            # requires fingerprint/commit/database/pending to
                            # match this plan before writing.
                            task['apply_migrations'] = True
                    else:
                        raise RuntimeError('schema_preview_required')
                    if task['schema_plan']['commit'] != target['commit']:
                        raise RuntimeError('schema_preview_changed')
                    if task['schema_plan']['pending'] and not task.get('apply_migrations'):
                        raise RuntimeError('pending_release_migrations')
                    if task['schema_plan']['pending'] and set(task['node_ids']) != set(self.nodes):
                        raise RuntimeError('all_enrolled_nodes_required')
                    if task.get('apply_migrations') and not task['schema_plan']['pending'] and not task.get('auto_apply_migrations'):
                        raise RuntimeError('schema_preview_changed')
                self.save(task)
                for n in ids:
                    if self.cancelled(task):
                        task['state'] = 'cancelled'
                        return
                    info = self.remote(n, 'snapshot')
                    task['original_commits'][n] = info.get('commit')
                    if not info.get('traffic_control') or not info.get('ready') or info.get('maintenance'):
                        raise RuntimeError('node_not_ready_for_upgrade')
                    try:
                        if tuple(map(int, target['version'].split('.'))) < tuple(map(int, info['version'].split('.'))):
                            raise RuntimeError('downgrade_not_supported')
                    except (KeyError, ValueError):
                        raise RuntimeError('running_build_not_official_release') from None
                    if info.get('version') == target['version'] and info.get('commit') == target['commit']:
                        continue
                    recovery = self.release_cache.get(info['version'])
                    if recovery is None:
                        recovery = release(info['version'])
                        self.release_cache[info['version']] = recovery
                    if recovery['commit'] != info['commit']:
                        raise RuntimeError('running_build_not_official_release')
                    arch = self.nodes[n].get('arch', 'amd64')
                    packages[n] = {'task_id': task['id'], 'release': {**target, 'asset': target['assets'][arch]},
                                   'recovery': {**recovery, 'asset': recovery['assets'][arch]}}
                self.save(task)
            if packages:
                if task['state'] == 'cancelled':
                    return
                if self.cfg.get('worker_transport') == 'bundled':
                    if task.get('preview_id'):
                        preview = self.task(task['preview_id'])
                        if (not preview or preview['kind'] != 'schema_preview' or preview['state'] != 'complete' or
                                set(preview['node_ids']) != set(self.nodes) or preview.get('version') != task['version']):
                            raise RuntimeError('schema_preview_required')
                        plan = preview['schema_plan']
                    elif task.get('auto_apply_migrations') and task.get('schema_plan'):
                        plan = task['schema_plan']
                    else:
                        raise RuntimeError('schema_preview_required')
                    if plan.get('commit') != task['target_commit']:
                        raise RuntimeError('schema_preview_changed')
                    task['schema_plan'] = plan
                    if packages and plan['pending'] and not task.get('apply_migrations'):
                        raise RuntimeError('pending_release_migrations')
                    if task.get('apply_migrations'):
                        if not plan['pending'] or self.cfg.get('migration_write_enabled') is not True:
                            raise RuntimeError('schema_write_not_authorized')
                        if packages:
                            task['migration_upgrade_plan'] = plan
                            task['migration_upgrade_in_progress'] = True
                            task['migration_applied_primary'] = next(n for n in self.nodes if self.nodes[n]['role'] == 'full')
                            self.save(task)
                            for node_id in staged:
                                self.mutate(task, node_id, 'cleanup', {'task_id': task['id']})
                            staged.clear()
                            task['state'] = 'applying_schema'
                            if not self.commit_migrations(task):
                                return
                        else:
                            task['state'] = 'applying_schema'
                            task['schema_in_progress'] = True
                            self.save(task)
                            self.prepare_schema(task)
                            if task['state'] == 'cancelled':
                                return
                            task.pop('schema_in_progress', None)
            elif is_upgrade and task.get('auto_apply_migrations') and task.get('apply_migrations'):
                task['migration_upgrade_plan'] = task['schema_plan']
                task['migration_upgrade_in_progress'] = True
                task['migration_applied_primary'] = next(n for n in self.nodes if self.nodes[n]['role'] == 'full')
                self.save(task)
                task['state'] = 'applying_schema'
                if not self.commit_migrations(task):
                    return
            if packages:
                for n, package in packages.items():
                    if self.cancelled(task):
                        task['state'] = 'cancelled'
                        return
                    self.step(task, n, 'preparing')
                    info = self.remote(n, 'snapshot')
                    if (not info.get('traffic_control') or not info.get('ready') or info.get('maintenance') or
                            info.get('commit') != task['original_commits'][n]):
                        raise RuntimeError('node_not_ready_for_upgrade')
                    staged.append(n)
                    self.mutate(task, n, 'stage', package)
                ids = staged
            for n in ids:
                if self.cancelled(task):
                    task['state']='cancelled'; return
                force_current = force_upgrade
                if task['kind']=='resume':
                    self.step(task, n, 'restoring')
                    self.resume_node(task, n)
                    continue
                before = self.remote(n, 'snapshot')
                if (task['kind']=='drain' and before.get('health') and before.get('maintenance') and
                        before.get('traffic_control') and before.get('active_requests') == 0):
                    self.step(task, n, 'node_complete')
                    continue
                if not force_current:
                    self.keep_capacity([n])
                self.step(task, n, 'forcing' if force_current else 'draining')
                active = n
                if not force_current:
                    self.change_routes(task, n, True)
                self.mutate(task, n, 'drain')
                if force_current:
                    info = self.remote(n, 'snapshot')
                    if not info.get('health') or not info.get('maintenance'):
                        raise RuntimeError('force_maintenance_failed')
                    if self.cancelled(task):
                        self.resume_node(task, n); active=None
                        task['state']='cancelled'; self.save(task); return
                else:
                    outcome = self.wait_for_drain(task, n)
                    force_current = outcome == 'force'
                    if outcome == 'abort':
                        self.resume_node(task, n)
                        active = None
                        task['state'] = 'cancelled'
                        return
                if is_upgrade:
                    if not force_upgrade:
                        self.keep_capacity([n])
                    if self.cancelled(task):
                        self.resume_node(task, n)
                        active = None
                        task['state'] = 'cancelled'
                        return
                    if force_current and not force_upgrade:
                        self.step(task, n, 'forcing')
                    self.step(task, n, 'installing')
                    install_started = True
                    self.mutate(task, n, 'install', {'task_id': task['id'], 'force': force_current})
                    self.step(task, n, 'verifying')
                    info = self.remote(n, 'snapshot')
                    if not info.get('database', {}).get('ok') or not info.get('redis', {}).get('ok') or info.get('commit')!=task['target_commit']:
                        raise RuntimeError('post_upgrade_dependencies_unhealthy')
                    self.resume_node(task, n)
                    info = self.remote(n, 'snapshot')
                    if not info.get('ready'):
                        raise RuntimeError('post_upgrade_readiness_unhealthy')
                    install_started=False
                self.step(task, n, 'node_complete')
                active=None
            task['state']='complete'
        except Exception as e:
            task['error'] = str(e)[:160] if isinstance(e, (ValueError, RuntimeError)) else type(e).__name__
            if task.get('schema_in_progress'):
                task['recovery'] = 'manual_recovery_required'
            if active and task.get('recovery') != 'manual_recovery_required':
                try:
                    if install_started:
                        self.step(task, active, 'recovering')
                        self.mutate(task, active, 'recover', {'task_id': task['id']})
                    self.resume_node(task, active)
                    task['recovery'] = 'restored'
                except Exception:
                    task['recovery'] = 'manual_recovery_required'
            task['state']='failed'
        finally:
            task.pop('drain_progress', None)
            if staged and task.get('recovery') != 'manual_recovery_required':
                # Keep the whole cleanup sequence nonterminal, including gaps
                # before/between individual persisted SSH intents.
                final_state = task['state']
                task['state'] = 'cleaning'
                self.save(task)
                for node_id in staged:
                    try:
                        self.mutate(task, node_id, 'cleanup', {'task_id': task['id']})
                    except Exception:
                        task.setdefault('cleanup_pending', []).append(node_id)
                        if task.get('recovery') == 'manual_recovery_required':
                            final_state = 'failed'
                            task['error'] = 'node_command_result_unknown'
                            break
                task['state'] = final_state
            self.save(task)
            self.refresh()


class HTTP(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def reply(self, data, status=200):
        raw=json.dumps({'code': 0 if status<400 else status, 'data': data} if status<400 else {'code': status, 'message': data}).encode()
        self.send_response(status)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self):
        try:
            if self.path == '/state':
                self.reply(self.server.controller.state())
            elif self.path == '/releases':
                items=github('/releases?per_page=15')
                self.reply([{'version': r['tag_name'][1:], 'published_at': r['published_at']} for r in items if not r['draft'] and not r['prerelease'] and re.fullmatch(r'v\d+\.\d+\.\d+',r['tag_name'])])
            else:
                self.reply('not_found',404)
        except Exception:
            self.reply('release_catalog_unavailable',503)

    def do_POST(self):
        try:
            length=int(self.headers.get('Content-Length', '0'))
            if not 0<=length<=16384:
                raise ValueError('request_too_large')
            data=json.loads(self.rfile.read(length) or b'{}')
            if not isinstance(data,dict):
                raise ValueError('object_required')
            if self.path=='/tasks':
                self.reply(self.server.controller.submit(data),202)
            elif self.path=='/refresh':
                threading.Thread(target=self.server.controller.refresh,daemon=True).start()
                self.reply({'accepted':True},202)
            elif re.fullmatch('/tasks/[a-f0-9-]{36}/reconcile',self.path):
                self.reply(self.server.controller.reconcile(self.path.split('/')[2]))
            elif re.fullmatch('/tasks/[a-f0-9-]{36}/cancel',self.path):
                self.reply(self.server.controller.cancel(self.path.split('/')[2]))
            elif re.fullmatch('/tasks/[a-f0-9-]{36}/drain-decision',self.path):
                self.reply(self.server.controller.decide_drain(self.path.split('/')[2], data))
            else:
                self.reply('not_found',404)
        except (ValueError,KeyError,TypeError) as e:
            self.reply(str(e)[:160],409)
        except Exception:
            self.reply('controller_failed',500)


class Server(socketserver.ThreadingMixIn,socketserver.UnixStreamServer):
    daemon_threads=True


def main():
    p=argparse.ArgumentParser()
    p.add_argument('--config',type=Path,required=True)
    p.add_argument('--state-dir',type=Path,required=True)
    p.add_argument('--socket',type=Path,required=True)
    a=p.parse_args()
    cfg=inventory(a.config)
    a.state_dir.mkdir(mode=0o700, parents=True, exist_ok=True)
    process_lock = open(a.state_dir/'controller.lock', 'w')
    fcntl.flock(process_lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    c=Controller(cfg,a.state_dir)
    # systemd provides a private RuntimeDirectory, never a shared /tmp socket.
    a.socket.parent.mkdir(mode=0o750,parents=True,exist_ok=True)
    if a.socket.exists():
        a.socket.unlink()
    with Server(str(a.socket),HTTP) as server:
        server.controller=c
        os.chmod(a.socket,0o660)
        threading.Thread(target=c.monitor,daemon=True).start()
        server.serve_forever()


if __name__=='__main__':
    main()
