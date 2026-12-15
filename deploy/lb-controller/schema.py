"""Explicit, preview-bound database preparation for an enrolled site."""
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile
import urllib.request

import node


def catalog(root, commit):
    path=root/('schema-'+commit+'.json')
    if path.is_file():
        return json.loads(path.read_text())
    prefix='sub2api-'+commit+'/backend/migrations/'
    files={}
    with urllib.request.urlopen('https://codeload.github.com/ranxi2001/sub2api/tar.gz/'+commit,timeout=30) as stream:
        with tarfile.open(fileobj=stream,mode='r|gz') as tar:
            for item in tar:
                if not item.name.startswith(prefix):
                    continue
                name=item.name[len(prefix):]
                if not re.fullmatch(r'[\w.-]+\.sql',name):
                    continue
                if not item.isfile() or item.size>4*1024*1024 or name in files:
                    raise RuntimeError('unexpected_schema_catalog')
                data=tar.extractfile(item).read().strip()
                if data:
                    files[name]=hashlib.sha256(data).hexdigest()
    if not files:
        raise RuntimeError('schema_catalog_unavailable')
    node.atomic_write(path,json.dumps(files,sort_keys=True).encode())
    return files


def observation(n, root, release, site):
    import psycopg2
    import yaml
    from ingress import safe_file
    info=node.unit(n)
    pid=info['MainPID'];proc=Path('/proc')/pid
    if pid=='0' or os.readlink(proc/'exe')!=n['binary_path'] or (proc/'cmdline').read_bytes()!=os.fsencode(n['binary_path'])+b'\0':
        raise RuntimeError('unexpected_running_binary')
    node.verify_network_namespace(pid)
    live=dict(v.split('=',1) for v in (proc/'environ').read_text().split('\0') if v)
    if live.get('DATA_DIR')!=n['data_dir'] or (live.get('CONFIG_FILE') or str(Path(n['data_dir'])/'config.yaml'))!=n['config_path']:
        raise RuntimeError('service_config_paths_mismatch')
    cfg=yaml.safe_load(Path(n['config_path']).read_text())
    if live.get('RUNTIME_ROLE',cfg.get('runtime',{}).get('role') or 'full')!=n['role']:
        raise RuntimeError('ha_role_changed')
    db=cfg['database']
    settings={k:live.get('DATABASE_'+k.upper(),db.get(k)) for k in ('host','port','dbname','user','password','sslmode')}
    with psycopg2.connect(**settings,connect_timeout=5,options='-c default_transaction_read_only=on -c statement_timeout=5000 -c work_mem=4MB') as conn:
        with conn.cursor() as cur:
            # Refuse to apply if the connections cannot prove they share a database.
            cur.execute('SELECT system_identifier::text, current_database(), pg_is_in_recovery() FROM pg_control_system()')
            system,database,replica=cur.fetchone()
            cur.execute('SELECT filename,checksum FROM public.schema_migrations')
            applied=dict(cur.fetchall())
    expected=catalog(root,release['commit'])
    legacy_path=Path('/etc/sub2api-lb')/site/'legacy-migrations.json'
    legacy={}
    if legacy_path.is_file():
        safe_file(legacy_path)
        legacy=json.loads(legacy_path.read_text())
    unknown=set(applied)-set(expected)
    if any(applied[k]!=legacy.get(k) for k in unknown) or any(applied[k]!=expected[k] for k in applied.keys() & expected.keys()):
        raise RuntimeError('unrecognized_migration_history')
    if n.get('migration_manifest'):
        pin=Path(n['migration_manifest']);safe_file(pin)
        if json.loads(pin.read_text()).get('binary_sha256')!=node.digest(proc/'exe'):
            raise RuntimeError('migration_pin_changed')
    dbid=hashlib.sha256((system+'\0'+database).encode()).hexdigest()
    fingerprint=hashlib.sha256(json.dumps([dbid,release['commit'],applied],sort_keys=True).encode()).hexdigest()
    env={k:v for k,v in live.items() if k.startswith('DATABASE_') or k in ('DATA_DIR','CONFIG_FILE')}
    env.update(CONFIG_FILE=n['config_path'],PATH='/usr/bin:/bin')
    return {'database':dbid,'fingerprint':fingerprint,'pending':sorted(expected.keys()-applied.keys()),
            'commit':release['commit'],'replica':replica},env,expected,unknown


def execute(site,n,root,action,args):
    import controller
    release=controller.release(args['version'])
    running=node.identity(n['binary_path'],n)
    if tuple(map(int,release['version'].split('.')))<tuple(map(int,running['version'].split('.'))):
        raise RuntimeError('downgrade_not_supported')
    observed,env,expected,unknown=observation(n,root,release,site)
    if action=='schema_preview':
        return observed
    if action=='schema_verify':
        if observed['pending'] or observed['database']!=args['database']:
            raise RuntimeError('schema_not_ready_for_rolling_upgrade')
        if n.get('migration_manifest'):
            path=Path(n['migration_manifest'])
            data=json.loads(path.read_text())
            data.update(migrations=expected,legacy_names=sorted(unknown))
            node.atomic_write(path,(json.dumps(data,indent=2)+'\n').encode(),path.stat().st_mode & 0o777)
        return observed
    if observed['fingerprint']!=args['fingerprint'] or n['role']!='full' or observed['replica']:
        raise RuntimeError('schema_preview_changed')
    if observed['pending']:
        with tempfile.TemporaryDirectory(dir=root) as tmp:
            archive,binary=Path(tmp)/'release.tar.gz',Path(tmp)/'sub2api'
            asset=release['assets'][n.get('arch','amd64')]
            node.download(asset['url'],archive,asset['sha256'])
            with tarfile.open(archive) as tar:
                files=[m for m in tar.getmembers() if m.name=='sub2api']
                if len(files)!=1 or not files[0].isfile() or files[0].size>node.MAX_ARCHIVE:
                    raise RuntimeError('unexpected_archive_layout')
                with tar.extractfile(files[0]) as src,binary.open('wb') as dst:
                    shutil.copyfileobj(src,dst,1024*1024)
            binary.chmod(0o755)
            identity=node.identity(binary)
            if identity['commit']!=release['commit'] or identity['version']!=release['version']:
                raise RuntimeError('release_identity_mismatch')
            again,env,_,_=observation(n,root,release,site)
            if again['fingerprint']!=observed['fingerprint'] or again['replica']:
                raise RuntimeError('schema_preview_changed')
            result=subprocess.run([str(binary),'-migrate-only'],env=env,capture_output=True,timeout=240)
            if result.returncode:
                raise RuntimeError('migration_apply_failed_check_history')
    result=observation(n,root,release,site)[0]
    if action=='schema_apply':
        result['applied']=observed['pending']
        result['replica']=False
    return result
