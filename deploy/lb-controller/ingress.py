"""Plan and withdraw backends in a dedicated, enrolled Nginx upstream file."""
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import re
import subprocess
import time
import urllib.error
import urllib.request

from node import atomic_write

CONF = Path('/etc/nginx/conf.d')
POOL = re.compile(r'(?m)^[ \t]*upstream\s+([A-Za-z0-9_-]+)\s*\{([^{}]+)\}', re.S)
SERVER = re.compile(r'^(\s*server\s+)([\d.]+:\d+)((?:\s+(?:weight=\d+|max_fails=\d+|fail_timeout=\d+[smh]?|backup))*)\s*;\s*$')


def safe_file(path):
    for item in (path, *path.parents):
        stat = item.lstat()
        if item.is_symlink() or stat.st_uid != 0 or stat.st_mode & 0o022:
            raise RuntimeError('ingress_file_untrusted')


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def probe(address, endpoint):
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect)
    try:
        with opener.open('http://' + address + '/' + endpoint, timeout=3) as response:
            return response.status == 200, response.headers.get('X-Sub2API-Instance', '')
    except (urllib.error.URLError, OSError):
        return False, ''


def parse(text):
    pool = POOL.fullmatch(text)
    if not pool:
        raise RuntimeError('ingress_dedicated_pool_required')
    servers = {}
    for line in pool[2].splitlines():
        if not line.strip() or re.fullmatch(r'\s*keepalive\s+\d+;\s*', line):
            continue
        match = SERVER.fullmatch(line)
        if not match:
            raise RuntimeError('ingress_unsupported_directive')
        address = match[2]
        host, port = address.split(':')
        ipaddress.IPv4Address(host)
        if address in servers or not 0 < int(port) < 65536:
            raise RuntimeError('ingress_invalid_backend')
        servers[address] = line
    if not servers:
        raise RuntimeError('ingress_no_alternate_backend')
    return pool[1], servers


def render(plan, excluded):
    addresses = {plan['members'][key] for key in excluded}
    lines = plan['original'].splitlines(keepends=True)
    for i, line in enumerate(lines):
        match = SERVER.fullmatch(line.rstrip('\r\n'))
        if match and match[2] in addresses:
            pos = line.index(';')
            lines[i] = line[:pos] + ' down' + line[pos:]
    text = ''.join(lines)
    if excluded:
        extra = ''.join('    server '+address+' backup;\n' for key,address in plan.get('standbys', {}).items() if key not in excluded)
        if extra:
            pos=text.rfind('}')
            text=text[:pos]+extra+text[pos:]
    return text


def blocks(text, pattern):
    for match in re.finditer(pattern, text, re.M):
        depth = 1
        for index in range(match.end(), len(text)):
            depth += (text[index] == '{') - (text[index] == '}')
            if depth == 0:
                yield match, text[match.end():index]
                break


def loaded(path, pool, site, domain):

    result = subprocess.run(['nginx', '-T'], capture_output=True, text=True, timeout=10)
    if result.returncode or '# configuration file '+str(path)+':' not in result.stdout:
        return False
    text = re.sub(r'(?m)^[ \t]*#.*$', '', result.stdout)
    for _, server in blocks(text, r'^[ \t]*server\s*\{'):
        names = re.findall(r'(?m)^\s*server_name\s+([^;]+);', server)
        if not any((name == domain if domain else name.split('.')[0] == site) for line in names for name in line.split()):
            continue
        locations = list(blocks(server, r'^[ \t]*location\s+([^{};]+?)\s*\{'))
        routed = False
        for match, body in locations:
            location = match[1].strip()
            relevant = any(key in location for key in ('v1','responses','messages','chat/completions','backend-api/codex'))
            passes = re.findall(r'\bproxy_pass\s+([^;]+);', body)
            if relevant and (not passes or any(v.split('/')[2:3] != [pool] for v in passes)):
                return False
            if (relevant or location == '/') and any(v.split('/')[2:3] == [pool] for v in passes):
                routed = True
        if routed:
            return True
    return False


def plan_file(state):
    return state / 'ingress-plan.json'


def file_parts(text, pool):
    matches = [m for m in POOL.finditer(text) if m[1] == pool]
    if len(matches) != 1:
        raise RuntimeError('ingress_configuration_changed')
    m = matches[0]
    return text[:m.start()], m[0], text[m.end():]


def context_hash(before, after):
    return hashlib.sha256((before+'\0'+after).encode()).hexdigest()


def load_plan(state, allow_pending=False):
    plan = json.loads(plan_file(state).read_text())
    path = Path(plan['path'])
    safe_file(path)
    before, block, after = file_parts(path.read_text(), plan['pool'])
    alternatives=[render(plan,plan['excluded'])]
    if 'pending' in plan:
        if not allow_pending:
            raise RuntimeError('ingress_change_unconfirmed')
        alternatives.append(render(plan,plan['pending']))
    if context_hash(before,after) != plan['context'] or block not in alternatives:
        raise RuntimeError('ingress_configuration_changed')
    return plan


def status(state):
    try:
        plan = load_plan(state)
        return {'configured': True, 'pool': plan['pool'], 'excluded': plan['excluded'],
                'members': list(plan['members']), 'fingerprint': plan['fingerprint']}
    except FileNotFoundError:
        return {'configured': False}
    except (OSError, ValueError, RuntimeError):
        return {'configured': False, 'error': 'ingress_configuration_changed'}


def prepare(site, state, ids, filename=None, domain=None, standbys=None):
    if len(ids) < 2 or len(set(ids.values())) != len(ids) or any(not re.fullmatch('[a-f0-9]{32}', v) for v in ids.values()):
        raise RuntimeError('ingress_node_identity_unavailable')
    if plan_file(state).exists():
        old = json.loads(plan_file(state).read_text())
        if old['excluded'] or 'pending' in old:
            raise RuntimeError('ingress_restore_first')
    matches = []
    for path in ([CONF / filename] if filename else sorted(CONF.glob('*.conf'))):
        if path.parent != CONF or not re.fullmatch(r'[A-Za-z0-9_-]+\.conf', path.name):
            raise RuntimeError('invalid_ingress_file')
        if not path.is_file() or path.stat().st_size > 32768:
            continue
        text = path.read_text()
        for pool in POOL.finditer(text):
            if not filename and not re.search(r'(?:^|[_-])'+re.escape(site)+r'(?:$|[_-])', pool[1]):
                continue
            safe_file(path)
            name, backends = parse(pool[0])
            members = {}
            for address in backends:
                ok, identity = probe(address, 'health')
                matched = next((key for key,v in ids.items() if ok and v == identity), None)
                if not matched or matched in members:
                    raise RuntimeError('ingress_backend_identity_mismatch')
                members[matched] = address
            additions={}
            for key,address in (standbys or {}).items():
                if key in members:
                    continue
                if not re.fullmatch(r'[0-9.]+:[0-9]+',address):
                    raise RuntimeError('invalid_ingress_file')
                host,port=address.split(':')
                ipaddress.IPv4Address(host)
                if not 0<int(port)<65536:
                    raise RuntimeError('invalid_ingress_file')
                ok,identity=probe(address,'health')
                if not ok or not identity or identity != ids.get(key) or not probe(address,'readyz')[0]:
                    raise RuntimeError('ingress_backend_identity_mismatch')
                additions[key]=address
            if len(members)+len(additions)<2:
                raise RuntimeError('ingress_no_alternate_backend')
            if sum(probe(address,'readyz')[0] for address in [*members.values(),*additions.values()]) < 2:
                raise RuntimeError('ingress_no_ready_replacement')
            if not loaded(path,name,site,domain):
                raise RuntimeError('ingress_pool_not_in_use')
            before, block, after = file_parts(text,name)
            matches.append({'path':str(path), 'original':block, 'context':context_hash(before,after),
                            'pool':name,'members':{**members,**additions},'standbys':additions,'excluded':[]})
    if len(matches) != 1:
        raise RuntimeError('ingress_pool_not_identified')
    plan = matches[0]
    plan['fingerprint'] = hashlib.sha256(json.dumps(plan, sort_keys=True).encode()).hexdigest()
    atomic_write(plan_file(state), json.dumps(plan).encode())
    return status(state)


def worker_pids(master):
    children = Path(f'/proc/{master}/task/{master}/children').read_text().split()
    result = set()
    for pid in children:
        try:
            title = Path(f'/proc/{pid}/cmdline').read_bytes().split(b'\x00', 1)[0].rstrip()
            if title.startswith(b'nginx: worker process'):
                result.add(pid)
        except FileNotFoundError:
            pass
    return result


def socket_inodes(pid):
    result = set()
    for fd in Path(f'/proc/{pid}/fd').glob('*'):
        try:
            link = os.readlink(fd)
        except FileNotFoundError:
            continue
        match = re.fullmatch(r'socket:\[(\d+)\]', link)
        if match:
            result.add(match[1])
    return result


def listening_sockets(master):
    result = set()
    tables = Path(f'/proc/{master}/net')
    for name in ('tcp', 'tcp6', 'unix'):
        file = tables / name
        if not file.exists():
            continue
        for row in file.read_text().splitlines()[1:]:
            fields = row.split()
            if name == 'unix':
                if len(fields) >= 7 and int(fields[3], 16) & 0x10000:
                    result.add(fields[6])
            elif len(fields) > 9 and fields[3] == '0A':
                result.add(fields[9])
    return result


def reload_pool():
    subprocess.run(['nginx', '-t'], check=True, capture_output=True, timeout=12)
    master = subprocess.check_output(['systemctl', 'show', 'nginx.service', '-p', 'MainPID', '--value'], text=True).strip()
    if not master.isdigit() or master == '0':
        raise RuntimeError('ingress_service_unavailable')
    before = worker_pids(master)
    listeners = listening_sockets(master)
    old = {pid: socket_inodes(pid) & listeners for pid in before}
    if not any(old.values()):
        raise RuntimeError('ingress_listener_unverified')
    subprocess.run(['systemctl', 'reload', 'nginx.service'], check=True, capture_output=True, timeout=15)
    deadline = time.monotonic() + 12
    while time.monotonic() < deadline:
        new = worker_pids(master) - before
        # During a graceful reload both generations can briefly accept connections.
        # Waiting for listener FDs (never established stream FDs) closes that gap.
        if new and all(not (socket_inodes(pid) & fds) for pid, fds in old.items()):
            live_listeners = listening_sockets(master)
            if any(socket_inodes(pid) & live_listeners for pid in new):
                return
        time.sleep(.1)
    raise RuntimeError('ingress_reload_unconfirmed')


def switch(state, target, withdraw, ids, fingerprint):
    plan = load_plan(state,allow_pending=not withdraw)
    if 'pending' in plan:
        # Confirm the on-disk generation before computing a new change. Only a
        # deliberate restore may reconcile an interrupted reload.
        path=Path(plan['path'])
        _,block,_=file_parts(path.read_text(),plan['pool'])
        reload_pool()
        if block == render(plan,plan['pending']):
            plan['excluded']=plan['pending']
        plan.pop('pending')
        atomic_write(plan_file(state),json.dumps(plan).encode())
    if plan['fingerprint'] != fingerprint:
        raise RuntimeError('ingress_configuration_changed')
    old = set(plan['excluded'])
    member = target in plan['members']
    new = old | {target} if withdraw and member else old - {target}
    candidates = set(plan['members']) - new if withdraw else ({target} if member else set(plan['members']) - new)
    def serving(key):
        address = plan['members'][key]
        ok, instance = probe(address, 'health')
        return ok and instance and instance == ids.get(key) and probe(address, 'readyz')[0]
    if not any(serving(key) for key in candidates):
        raise RuntimeError('ingress_no_ready_replacement' if withdraw else 'ingress_target_not_ready')
    if new == old:
        return status(state)
    path = Path(plan['path'])
    mode = path.stat().st_mode & 0o777
    before, current, after = file_parts(path.read_text(),plan['pool'])
    if context_hash(before,after) != plan['context'] or current != render(plan,old):
        raise RuntimeError('ingress_configuration_changed')
    previous = (before + current + after).encode()
    updated = (before + render(plan,new) + after).encode()
    plan['pending']=sorted(new)
    atomic_write(plan_file(state),json.dumps(plan).encode())
    try:
        atomic_write(path, updated, mode)
        reload_pool()
        plan['excluded'] = sorted(new)
        plan.pop('pending',None)
        atomic_write(plan_file(state), json.dumps(plan).encode())
    except Exception as exc:
        # A concurrent operator edit must never be overwritten during recovery.
        if path.read_bytes() != updated:
            raise RuntimeError('ingress_configuration_changed') from exc
        atomic_write(path, previous, mode)
        try:
            reload_pool()
        except Exception:
            raise RuntimeError('node_command_result_unknown') from None
        plan.pop('pending',None)
        plan['excluded']=sorted(old)
        atomic_write(plan_file(state),json.dumps(plan).encode())
        raise RuntimeError('ingress_reload_failed') from None
    return status(state)
