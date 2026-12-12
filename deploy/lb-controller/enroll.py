#!/usr/bin/env python3
"""Enroll a Linux package installation into its root-authorized site inventory."""
import argparse
import ast
import json
from pathlib import Path
import platform
import re
import subprocess

import bootstrap
import controller
import ingress
import node


def run(*args):
    subprocess.run(args, check=True, capture_output=True, timeout=45)


def detect(binary):
    """Automatic adoption only for already write-enabled site keys on this binary."""
    matched=[]
    authorized=Path('/root/.ssh/authorized_keys')
    if not authorized.is_file():
        return []
    ingress.safe_file(authorized)
    keys=authorized.read_text().splitlines()
    for path in Path('/etc/sub2api-lb').glob('*/node.json'):
        ingress.safe_file(path)
        site=path.parent.name
        if not bootstrap.SITE.fullmatch(site) or Path(json.loads(path.read_text())['binary_path'])!=binary:
            continue
        approved=any(line.endswith(' sub2api-lb-'+site) and
                     (line.startswith('restrict,command="/usr/bin/python3 /opt/sub2api-lb/'+site+'/roll-v')
                      or line.startswith('restrict,command="/usr/bin/python3 /usr/local/lib/sub2api-lb/'+site+'/bootstrap.py node '+site+'" '))
                     for line in keys)
        if approved:
            matched.append(site)
    if len(matched)>1:
        raise ValueError('more than one matching site; specify SUB2API_LB_SITE')
    return matched


def require_idle(root):
    import sqlite3
    db=root.parent/'tasks.sqlite'
    if db.is_file():
        with sqlite3.connect('file:'+str(db)+'?mode=ro',uri=True) as conn:
            for row in conn.execute('SELECT payload FROM tasks'):
                task=json.loads(row[0])
                unresolved=(task['state']=='interrupted' or task.get('recovery')=='manual_recovery_required') and not task.get('reconciled_at')
                if task['state'] not in controller.TERMINAL or 'pending_mutation' in task or unresolved:
                    raise ValueError('resolve the active site task before enrollment')


def install(site, version, archive, binary):
    directory = Path('/etc/sub2api-lb') / site
    path = directory/'node.json'
    ingress.safe_file(path)
    local = json.loads(path.read_text())
    if Path(local['binary_path']) != binary:
        raise ValueError('enrollment binary differs from installed service')
    controller_cfg = directory/'config.json'
    cfg = controller.inventory(controller_cfg) if controller_cfg.exists() else None
    if cfg and (cfg['site_id'] != site or local not in cfg['nodes']):
        raise ValueError('controller and local node inventories disagree')
    root = bootstrap.site_root(site)
    arch = {'x86_64':'amd64', 'aarch64':'arm64'}[platform.machine()]
    for role in ('controller','node'):
        if (root/(role+'-current')).exists():
            installed = json.loads((bootstrap.active(root,role)/'bundle.json').read_text())['version']
            if tuple(map(int,installed.split('.'))) > tuple(map(int,version.split('.'))):
                return
    release = controller.release(version)
    bundle = bootstrap.install_bundle(root, release, arch, archive)
    # This seed is a root-only control surface, separate from the service user's install tree.
    seed = Path('/usr/local/lib/sub2api-lb') / site
    seed.mkdir(parents=True, exist_ok=True, mode=0o755)
    ingress.safe_file(seed)
    for name in bootstrap.FILES:
        node.atomic_write(seed/name, (bundle/name).read_bytes(), 0o644)
    forced = '/usr/bin/python3 ' + str(seed/'bootstrap.py') + ' node ' + site
    authorized = Path('/root/.ssh/authorized_keys')
    ingress.safe_file(authorized)
    lines = authorized.read_text().splitlines(keepends=True)
    indexes = [i for i,s in enumerate(lines) if s.rstrip().endswith(' sub2api-lb-'+site)]
    if len(indexes) != 1:
        raise ValueError('a unique dedicated site key must be enrolled')
    i = indexes[0]
    match = re.fullmatch(r'restrict,command="([^"]+)" (ssh-ed25519 [A-Za-z0-9+/=]+ sub2api-lb-[a-z0-9_-]+)\s*', lines[i])
    if not match:
        raise ValueError('existing site key restriction not recognized')
    old = match[1]
    old_snapshot = '/usr/bin/python3 /opt/sub2api-lb/'+site+'/snapshot-worker.py '+str(path)
    if old not in (forced, old_snapshot):
        # Preserve known local adapters, including their schema and environment checks.
        pattern = r'/usr/bin/python3 (/opt/sub2api-lb/'+re.escape(site)+r'/roll-v[0-9.]+/[A-Za-z0-9_-]+\.py)'
        adapter = re.fullmatch(pattern, old)
        if not adapter:
            raise ValueError('custom worker needs an enrolled adapter')
        ingress.safe_file(Path(adapter[1]))
        # Import only the literal, operator-reviewed retired migration checksums.
        existing_policy = Path(adapter[1]).with_name('us_rollout.py')
        if existing_policy.is_file() and not (directory/'legacy-migrations.json').exists():
            ingress.safe_file(existing_policy)
            for statement in ast.parse(existing_policy.read_text()).body:
                if isinstance(statement,ast.Assign) and any(isinstance(t,ast.Name) and t.id=='LEGACY' for t in statement.targets):
                    legacy=ast.literal_eval(statement.value)
                    if not isinstance(legacy,dict) or not all(re.fullmatch(r'[a-zA-Z0-9_]+\.sql',k) and re.fullmatch('[a-f0-9]{64}',v) for k,v in legacy.items()):
                        raise ValueError('invalid registered migration history')
                    node.atomic_write(directory/'legacy-migrations.json',json.dumps(legacy).encode())
                    break
        node.atomic_write(directory/'adapter.json', json.dumps({'script':adapter[1]}).encode())
    unit = 'sub2api-lb-'+site+'.service'
    running = cfg and subprocess.run(['systemctl','is-active','--quiet',unit]).returncode == 0
    if cfg:
        require_idle(root)
    if running:
        # The controller holds this lock for its lifetime. Recheck durable tasks after stopping it.
        run('systemctl','stop',unit)
    try:
        if cfg:
            require_idle(root)
        node.atomic_write(root/'node-current', release['commit'].encode())
        lines[i] = 'restrict,command="'+forced+'" '+match[2]+'\n'
        node.atomic_write(authorized, ''.join(lines).encode())
        if cfg:
            node.atomic_write(root/'controller-current', release['commit'].encode())
            cfg['worker_transport'] = 'bundled'
            node.atomic_write(controller_cfg, (json.dumps(cfg,indent=2)+'\n').encode())
            group = 'sub2api-lb-'+site
            if subprocess.run(['getent','group',group], stdout=subprocess.DEVNULL).returncode:
                run('groupadd','--system',group)
            service = f"""[Unit]
Description=Sub2API enrolled site worker controller
After=network-online.target
[Service]
ExecStart=/usr/bin/python3 {seed}/bootstrap.py controller {site}
User=root
Group={group}
RuntimeDirectory={group}
RuntimeDirectoryMode=0750
StateDirectory={group}
StateDirectoryMode=0700
UMask=0027
Restart=on-failure
RestartSec=2
ProtectHome=true
ProtectSystem=strict
NoNewPrivileges=true
MemoryMax=256M
[Install]
WantedBy=multi-user.target
"""
            node.atomic_write(Path('/etc/systemd/system')/unit,service.encode(),0o644)
            # Override any previously installed ExecStart drop-in without deleting other policy.
            drop = Path('/etc/systemd/system')/(unit+'.d')
            drop.mkdir(exist_ok=True)
            node.atomic_write(drop/'zzzz-bundled-runtime.conf',f'[Service]\nExecStart=\nExecStart=/usr/bin/python3 {seed}/bootstrap.py controller {site}\n'.encode(),0o644)
            app = Path('/etc/systemd/system')/(local['service']+'.d')
            app.mkdir(exist_ok=True)
            node.atomic_write(app/'zzzz-lb-controller.conf',f'[Service]\nSupplementaryGroups={group}\nEnvironment=SUB2API_LB_SOCKET=/run/{group}/controller.sock\n'.encode(),0o644)
            run('systemctl','daemon-reload')
            run('systemctl','enable','--now',unit)
    finally:
        if running:
            run('systemctl','start',unit)


if __name__ == '__main__':
    p=argparse.ArgumentParser()
    p.add_argument('--site')
    p.add_argument('--version', required=True)
    p.add_argument('--archive', required=True, type=Path)
    p.add_argument('--binary', required=True, type=Path)
    a=p.parse_args()
    if a.site and not bootstrap.SITE.fullmatch(a.site):
        p.error('invalid site')
    for site in ([a.site] if a.site else detect(a.binary)):
        install(site,a.version,a.archive,a.binary)
