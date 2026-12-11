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
    if not 10 <= cfg.get('drain_timeout_seconds', 300) <= 3600:
        raise ValueError('invalid drain timeout')
    if cfg.get('ssh_config') and not Path(cfg['ssh_config']).is_absolute():
        raise ValueError('SSH config must be absolute')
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
        self.shutdown = threading.Event()
        self.cache = {}
        self.history = []
        self.release_cache = {}
        for t in self.tasks(limit=None):
            if t['state'] not in TERMINAL or 'pending_mutation' in t:
                t['state'] = 'interrupted'
                t['error'] = 'controller_restarted_inspect_nodes_before_retry'
                if 'pending_mutation' in t:
                    t['recovery'] = 'manual_recovery_required'
                self.save(t)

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
                task['cancel_requested'] = task.get('cancel_requested', False) or json.loads(previous[0]).get('cancel_requested', False)
            self.db.execute('UPDATE tasks SET payload=? WHERE id=?', (json.dumps(task), task['id']))
            self.db.commit()

    def remote(self, node_id, action, args=None):
        n = self.nodes[node_id]
        spec = {'node': {**n, 'drain_timeout_seconds': self.cfg.get('drain_timeout_seconds', 300)}, 'action': action, 'args': args or {}}
        script = 'SPEC = '+repr(spec)+'\n'+Path(__file__).with_name('node.py').read_text()
        cmd = ['ssh', '-o', 'BatchMode=yes', '-o', 'StrictHostKeyChecking=yes', '-o', 'ConnectTimeout=8']
        if self.cfg.get('ssh_config'):
            cmd += ['-F', self.cfg['ssh_config']]
        cmd += ['--', n['ssh'], 'sudo -n python3 -' if n.get('sudo', True) else 'python3 -']
        start = time.monotonic()
        timeout = 650 if action in ('stage', 'install', 'recover') else 35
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
            return {'configured': True, 'routing_enabled': self.cfg.get('readiness_lb_confirmed') is True, 'site_id': self.cfg['site_id'], 'nodes': rows, 'tasks': self.tasks(), 'history': self.history, 'sample_interval_seconds': 15}

    def monitor(self):
        while not self.shutdown.is_set():
            self.refresh()
            self.shutdown.wait(15)

    def submit(self, payload):
        if set(payload) - {'id', 'kind', 'node_ids', 'version'}:
            raise ValueError('unexpected_task_fields')
        task_id = str(uuid.UUID(payload['id']))
        if payload['id'] != task_id:
            raise ValueError('canonical_task_id_required')
        if payload['kind'] not in ('drain', 'resume', 'upgrade', 'force_upgrade'):
            raise ValueError('invalid_task_kind')
        ids = payload['node_ids']
        if not isinstance(ids, list) or not ids or len(ids)>32 or any(not isinstance(n, str) for n in ids) or len(set(ids))!=len(ids) or any(n not in self.nodes for n in ids):
            raise ValueError('invalid_target_nodes')
        if payload['kind'] in ('drain', 'upgrade') and self.cfg.get('readiness_lb_confirmed') is not True:
            raise ValueError('external_readiness_check_not_confirmed')
        if payload['kind'] in ('upgrade', 'force_upgrade') and not re.fullmatch('[0-9]+\.[0-9]+\.[0-9]+', payload.get('version', '')):
            raise ValueError('stable_release_required')
        fingerprint = hashlib.sha256(json.dumps(payload, sort_keys=True).encode()).hexdigest()
        with self.lock:
            row = self.db.execute('SELECT fingerprint,payload FROM tasks WHERE id=?', (task_id,)).fetchone()
            if row:
                if row[0] != fingerprint:
                    raise ValueError('task_id_conflict')
                return json.loads(row[1])
            tasks = self.tasks(limit=None)
            if any('pending_mutation' in t or ((t['state'] == 'interrupted' or t.get('recovery') == 'manual_recovery_required') and not t.get('reconciled_at')) for t in tasks):
                raise ValueError('interrupted_task_requires_reconciliation')
            if any(t['state'] not in TERMINAL for t in tasks):
                raise ValueError('site_task_already_running')
            # Do not let retention hide an unfinished task: submit only one job.
            task = dict(payload, state='queued', steps=[], created_at=time.time(), updated_at=time.time(), cancel_requested=False)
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

    def reconcile(self, task_id):
        with self.lock:
            task = self.task(task_id)
            if task is None or task['state'] not in TERMINAL or (task['state'] != 'interrupted' and task.get('recovery') != 'manual_recovery_required' and 'pending_mutation' not in task):
                raise ValueError('only_interrupted_tasks_can_be_reconciled')
        observations = {}
        for n in task['node_ids']:
            info = self.remote(n, 'snapshot')
            if info.get('mutation_in_progress') is not False or not info.get('health') or not info.get('ready') or info.get('maintenance') is not False:
                raise ValueError('node_requires_manual_recovery_before_reconciliation')
            observations[n] = {k: info.get(k) for k in ('version', 'commit', 'binary_sha256')}
        task['reconciled_at'] = time.time()
        task['observed_after_interruption'] = observations
        if 'pending_mutation' in task:
            task['reconciled_mutation'] = task.pop('pending_mutation')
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
        is_upgrade = task['kind'] in ('upgrade', 'force_upgrade')
        force_upgrade = task['kind'] == 'force_upgrade'
        try:
            ids = sorted(task['node_ids'], key=lambda n: self.nodes[n]['role']=='full')
            prepared = {}
            if is_upgrade:
                target = release(task['version'])
                task['target_commit'] = target['commit']
                self.save(task)
                for n in ids:
                    if self.cancelled(task):
                        task['state']='cancelled'; return
                    self.step(task, n, 'preparing')
                    info = self.remote(n, 'snapshot')
                    if not info.get('traffic_control') or not info.get('ready') or info.get('maintenance'):
                        raise RuntimeError('node_not_ready_for_upgrade')
                    try:
                        if tuple(map(int, target['version'].split('.'))) < tuple(map(int, info['version'].split('.'))):
                            raise RuntimeError('downgrade_not_supported')
                    except (KeyError, ValueError):
                        raise RuntimeError('running_build_not_official_release') from None
                    if info.get('version')==target['version'] and info.get('commit')==target['commit']:
                        continue
                    arch = self.nodes[n].get('arch', 'amd64')
                    recovery = self.release_cache.get(info['version'])
                    if recovery is None:
                        recovery = release(info['version'])
                        self.release_cache[info['version']] = recovery
                    if recovery['commit'] != info['commit']:
                        raise RuntimeError('running_build_not_official_release')
                    selected = {**target, 'asset': target['assets'][arch]}
                    old = {**recovery, 'asset': recovery['assets'][arch]}
                    prepared[n] = self.mutate(task, n, 'stage', {'task_id': task['id'], 'release': selected, 'recovery': old})
                ids = [n for n in ids if n in prepared]
            for n in ids:
                if self.cancelled(task):
                    task['state']='cancelled'; return
                if task['kind']=='resume':
                    self.step(task, n, 'restoring')
                    self.mutate(task, n, 'resume')
                    continue
                before = self.remote(n, 'snapshot')
                if task['kind']=='drain' and before.get('health') and before.get('maintenance'):
                    self.step(task, n, 'node_complete')
                    continue
                if not force_upgrade:
                    self.keep_capacity([n])
                self.step(task, n, 'forcing' if force_upgrade else 'draining')
                active = n
                self.mutate(task, n, 'drain')
                if force_upgrade:
                    info = self.remote(n, 'snapshot')
                    if not info.get('health') or not info.get('maintenance'):
                        raise RuntimeError('force_maintenance_failed')
                    if self.cancelled(task):
                        self.mutate(task, n, 'resume'); active=None
                        task['state']='cancelled'; self.save(task); return
                else:
                    deadline = time.monotonic()+self.cfg.get('drain_timeout_seconds', 300)
                    while True:
                        info = self.remote(n, 'snapshot')
                        if info.get('health') and info.get('maintenance') and info.get('active_requests') == 0:
                            break
                        if time.monotonic() >= deadline:
                            raise RuntimeError('drain_timeout_no_force_kill')
                        if self.cancelled(task):
                            self.mutate(task, n, 'resume'); active=None
                            task['state']='cancelled'; self.save(task); return
                        time.sleep(2)
                if is_upgrade:
                    if not force_upgrade:
                        self.keep_capacity([n])
                    self.step(task, n, 'installing')
                    install_started = True
                    self.mutate(task, n, 'install', {'task_id': task['id'], 'force': force_upgrade})
                    self.step(task, n, 'verifying')
                    info = self.remote(n, 'snapshot')
                    if not info.get('database', {}).get('ok') or not info.get('redis', {}).get('ok') or info.get('commit')!=task['target_commit']:
                        raise RuntimeError('post_upgrade_dependencies_unhealthy')
                    self.mutate(task, n, 'resume')
                    info = self.remote(n, 'snapshot')
                    if not info.get('ready'):
                        raise RuntimeError('post_upgrade_readiness_unhealthy')
                    install_started=False
                self.step(task, n, 'node_complete')
                active=None
            task['state']='complete'
        except Exception as e:
            task['error'] = str(e)[:160] if isinstance(e, (ValueError, RuntimeError)) else type(e).__name__
            if active and task.get('recovery') != 'manual_recovery_required':
                try:
                    if install_started:
                        self.step(task, active, 'recovering')
                        self.mutate(task, active, 'recover', {'task_id': task['id']})
                    self.mutate(task, active, 'resume')
                    task['recovery'] = 'restored'
                except Exception:
                    task['recovery'] = 'manual_recovery_required'
            task['state']='failed'
        finally:
            if is_upgrade and task.get('recovery') != 'manual_recovery_required':
                # Keep the whole cleanup sequence nonterminal, including gaps
                # before/between individual persisted SSH intents.
                final_state = task['state']
                task['state'] = 'cleaning'
                self.save(task)
                for node_id in task['node_ids']:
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
