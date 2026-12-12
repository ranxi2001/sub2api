#!/usr/bin/env python3
"""Fixed SSH entry point and controller launcher installed by the Linux package."""
import argparse
import fcntl
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import uuid

import node

FILES = ('bootstrap.py', 'controller.py', 'node.py', 'ingress.py', 'schema.py')
VERSION = re.compile(r'[0-9]+\.[0-9]+\.[0-9]+')
COMMIT = re.compile(r'[a-f0-9]{40}')
SITE = re.compile(r'[a-z0-9_-]{1,64}')


def site_root(site):
    if not SITE.fullmatch(site):
        raise RuntimeError('invalid_site')
    root = Path('/var/lib/sub2api-lb-' + site) / 'workers'
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    for path in (root, *root.parents):
        st = path.lstat()
        if path.is_symlink() or st.st_uid != 0 or st.st_mode & 0o022:
            raise RuntimeError('unsafe_worker_directory')
    return root


def active(root, role):
    sha = (root / (role + '-current')).read_text().strip()
    if not COMMIT.fullmatch(sha):
        raise RuntimeError('invalid_worker_pointer')
    return root / sha


def install_bundle(root, release, arch, archive=None):
    dest = root / release['commit']
    if not COMMIT.fullmatch(release['commit']):
        raise RuntimeError('invalid_release_commit')
    if dest.exists():
        meta = json.loads((dest/'bundle.json').read_text())
        if meta != {'version': release['version'], 'commit': release['commit']}:
            raise RuntimeError('worker_bundle_conflict')
        return dest
    asset = release['assets'][arch]
    with tempfile.TemporaryDirectory(dir=root) as tmp:
        folder = Path(tmp)
        if archive is None:
            archive = folder/'official.tar.gz'
            node.download(asset['url'], archive, asset['sha256'])
        elif node.digest(archive) != asset['sha256']:
            raise RuntimeError('release_checksum_mismatch')
        out = folder/'bundle'
        out.mkdir(mode=0o700)
        with tarfile.open(archive) as src:
            for name in FILES:
                entries = [m for m in src.getmembers() if m.name == 'deploy/lb-controller/' + name]
                if len(entries) != 1 or not entries[0].isfile() or not 0 < entries[0].size <= 256*1024:
                    raise RuntimeError('release_has_no_worker_bundle')
                node.atomic_write(out/name, src.extractfile(entries[0]).read(), 0o644)
        meta = {'commit': release['commit'], 'version': release['version']}
        node.atomic_write(out/'bundle.json', json.dumps(meta).encode(), 0o644)
        os.rename(out, dest)
    return dest


def select(root, role, version, arch, archive=None):
    import controller
    if role not in ('node', 'controller') or not VERSION.fullmatch(version):
        raise RuntimeError('invalid_worker_version')
    with (root/'install.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        pointer = root/(role+'-current')
        if pointer.exists():
            meta = json.loads((active(root, role)/'bundle.json').read_text())
            if tuple(map(int, version.split('.'))) < tuple(map(int, meta['version'].split('.'))):
                raise RuntimeError('worker_downgrade_refused')
        release = controller.release(version)
        dest = install_bundle(root, release, arch, archive)
        node.atomic_write(pointer, release['commit'].encode())
        return json.loads((dest/'bundle.json').read_text())


def read_spec(inventory):
    line = sys.stdin.buffer.readline(32769)
    if len(line) > 32768:
        raise RuntimeError('request_too_large')
    spec = json.loads(line)
    supplied = dict(spec['node'])
    timeout = supplied.pop('drain_timeout_seconds', 300)
    if supplied != inventory or type(timeout) != int or not 10 <= timeout <= 3600:
        raise RuntimeError('inventory_mismatch')
    args, action = spec['args'], spec['action']
    fields = {'snapshot': (), 'drain': (), 'resume': (), 'cleanup': ('task_id',), 'recover': ('task_id',),
              'stage': ('task_id', 'release', 'recovery'), 'install': ('task_id', 'force'), 'sync_workers': ('version',),
              'schema_preview': ('version',), 'schema_apply': ('version','fingerprint'), 'schema_verify': ('version','database'),
              'check_ingress': ('instances',), 'route_off': ('target', 'instances', 'fingerprint'),
              'route_on': ('target', 'instances', 'fingerprint')}
    if action not in fields or type(args) != dict or set(args) != set(fields[action]):
        raise RuntimeError('invalid_worker_action')
    if 'task_id' in args and str(uuid.UUID(args['task_id'])) != args['task_id']:
        raise RuntimeError('invalid_task_id')
    if 'force' in args and type(args['force']) != bool:
        raise RuntimeError('invalid_force_flag')
    if 'instances' in args:
        ids = args['instances']
        if not isinstance(ids, dict) or not 1 <= len(ids) <= 32 or any(not SITE.fullmatch(k) or not re.fullmatch('[a-f0-9]{32}', v) for k,v in ids.items()):
            raise RuntimeError('invalid_node_identity')
    return {**inventory, 'drain_timeout_seconds': timeout}, action, args


def ensure_dependencies():
    from importlib.util import find_spec
    missing = []
    if find_spec('yaml') is None:
        missing.append('python3-yaml')
    if find_spec('psycopg2') is None:
        missing.append('python3-psycopg2')
    if not shutil.which('redis-cli'):
        missing.append('redis-tools')
    if missing:
        if not shutil.which('apt-get'):
            raise RuntimeError('worker_dependencies_unavailable')
        # Fixed distro packages only. Never run pip builds or a browser-supplied command.
        env = {'PATH':'/usr/sbin:/usr/bin:/sbin:/bin','DEBIAN_FRONTEND':'noninteractive'}
        p = subprocess.run(['apt-get','-y','--no-install-recommends','install',*missing],
                           env=env,capture_output=True,timeout=180)
        if p.returncode:
            raise RuntimeError('worker_dependency_install_failed')


def dispatch(site, inventory, root, spec):
    import controller
    import ingress
    n, action, args = spec
    if action.startswith('schema_'):
        import schema
        with open('/run/lock/sub2api-lb-'+n['service']+'.lock','a') as lock:
            fcntl.flock(lock,fcntl.LOCK_EX|fcntl.LOCK_NB)
            return schema.execute(site,n,root,action,args)
    if action == 'sync_workers':
        ensure_dependencies()
        return select(root, 'node', args['version'], n.get('arch', 'amd64'))
    if action in ('check_ingress', 'route_off', 'route_on'):
        with (root/'ingress.lock').open('a') as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            if action == 'check_ingress':
                return ingress.prepare(site, root, args['instances'], n.get('nginx_pool_file'), n.get('ingress_domain'), n.get('nginx_backup_addresses'))
            return ingress.switch(root, args['target'], action=='route_off', args['instances'], args['fingerprint'])
    if action != 'snapshot' and not (root/'node-current').exists():
        raise RuntimeError('worker_sync_required')
    if action == 'stage':
        for key in ('release', 'recovery'):
            verified = controller.release(args[key]['version'])
            verified['asset'] = verified['assets'][n.get('arch', 'amd64')]
            if verified != args[key]:
                raise RuntimeError('release_metadata_mismatch')
    # A root-enrolled adapter preserves a site's existing HA guard and service policy.
    # Its path is fixed locally. Only our validated SPEC is passed, never client code.
    adapter = Path('/etc/sub2api-lb') / site / 'adapter.json'
    if adapter.exists():
        if adapter.stat().st_uid or adapter.stat().st_mode & 0o022:
            raise RuntimeError('unsafe_site_adapter')
        script = Path(json.loads(adapter.read_text())['script'])
        ingress.safe_file(script)
        if not script.is_absolute() or script.suffix != '.py':
            raise RuntimeError('unsafe_site_adapter')
        data = 'SPEC = '+repr({'node':n,'action':action,'args':args})+'\n'
        p = subprocess.run(['/usr/bin/python3', str(script)], input=data, text=True, capture_output=True,
                           timeout=1300 if action in ('stage','install','recover') else 32)
        value = json.loads(p.stdout)
        if not value.get('ok'):
            err = value.get('error', '')
            raise RuntimeError(err if re.fullmatch('[a-z_]+(:[a-z0-9_-]+)?', err) else 'site_adapter_failed')
        result = value['result']
    else:
        result = node.execute(n, action, args)
    if action == 'snapshot':
        try:
            meta = json.loads((active(root,'node')/'bundle.json').read_text())
        except FileNotFoundError:
            meta = {'version':None, 'commit':None}
        result.update(worker_version=meta['version'], worker_commit=meta['commit'], bundled_worker=True,
                      ingress=ingress.status(root))
        if not result.get('instance'):
            result['instance'] = node.probe(n).get('instance', '')
    return result


def main():
    p = argparse.ArgumentParser()
    p.add_argument('role', choices=('node', 'controller'))
    p.add_argument('site')
    p.add_argument('--active', action='store_true', help=argparse.SUPPRESS)
    a = p.parse_args()
    root = site_root(a.site)
    try:
        file = active(root, a.role)/'bootstrap.py'
    except FileNotFoundError:
        # The fixed seed can diagnose an empty node installation and accept its first sync.
        if a.role != 'node':
            raise
        file = Path(__file__).resolve()
    if not a.active:
        os.execv(sys.executable, [sys.executable, str(file), a.role, a.site, '--active'])
    directory = Path('/etc/sub2api-lb') / a.site
    if a.role == 'controller':
        os.execv(sys.executable, [sys.executable, str(file.with_name('controller.py')), '--config', str(directory/'config.json'),
                 '--socket', '/run/sub2api-lb-'+a.site+'/controller.sock', '--state-dir', str(root.parent)])
    try:
        cfg = directory/'node.json'
        from ingress import safe_file
        safe_file(cfg)
        inventory = json.loads(cfg.read_text())
        result = dispatch(a.site, inventory, root, read_spec(inventory))
        print(json.dumps({'ok':True,'result':result}))
    except Exception as exc:
        error = str(exc) if type(exc) is RuntimeError and re.fullmatch('[a-z_]+(:[a-z0-9_-]+)?', str(exc)) else type(exc).__name__
        print(json.dumps({'ok':False,'error':error}))


if __name__ == '__main__':
    main()
