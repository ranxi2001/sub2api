"""Offline export from a stopped, trusted Open WebUI 0.13.5 snapshot. Default: dry run."""
import argparse
from contextlib import closing
import hashlib
import json
from pathlib import Path
import re
import shutil
import sqlite3
import sys


def check(ok, message):
    if not ok:
        raise ValueError(message)


def mapping(pairs):
    result = {}
    for email, uid in pairs:
        email = email.casefold()
        check(re.fullmatch(r'[^@\s]+@[^@\s]+', email) and email not in result, 'invalid or duplicate email')
        check(type(uid) is int and 0 < uid < 2**63, 'expected positive integer uid')
        result[email] = f'u{uid}@chat.example.com'
    check(result and len(set(result.values())) == len(result), 'empty or many-to-one map')
    return result


def digest(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def regular(path):
    check(path.is_file() and path.resolve() == path and path.stat().st_nlink == 1, 'unsafe or missing file')
    return path


def snapshot(root):
    path = regular(root / 'webui.db')
    for suffix in ('-wal', '-shm', '-journal'):
        check(not (root / (path.name + suffix)).exists(), 'stop WebUI and checkpoint SQLite first')
    db = sqlite3.connect(path.as_uri() + '?mode=ro&immutable=1', uri=True)
    db.execute('pragma trusted_schema=off')
    check(db.execute('pragma integrity_check').fetchall() == [('ok',)], 'SQLite integrity failure')
    check(db.execute('select * from alembic_version').fetchall() == [('5e7a2c9d4b13',)], 'unexpected schema')
    return db


def schema(db):
    return db.execute("""select type,name,sql from sqlite_master
        where name not like 'sqlite_%' and sql is not null order by type desc,name""").fetchall()


def copy_row(db, table, row):
    db.execute(f'insert into "{table}" values (' + ','.join('?' for _ in row) + ')', tuple(row.values()))


def references(value, owner, files):
    if isinstance(value, list):
        for item in value:
            references(item, owner, files)
    elif isinstance(value, dict):
        for item in value.get('files') or []:
            inner = item.get('file') or {}
            fid = item.get('id') or inner.get('id')
            check(files.get(fid) == owner and inner.get('id', fid) == fid, 'missing or foreign attachment')
            for obj in (item, inner):
                check(obj.get('user_id', owner) == owner, 'attachment owner mismatch')
                for ref in re.findall(r'/api/v1/files/([^/?#]+)', obj.get('url') or ''):
                    check(ref == fid, 'attachment URL mismatch')
        for child in value.values():
            references(child, owner, files)


def build(src, out, root, destination, emails):
    # Create empty tables, never copy the source DB, credentials, sessions or ACLs.
    out.execute('pragma trusted_schema=off')
    for kind, name, sql in schema(src):
        check(kind in ('table', 'index') and re.fullmatch(r'\w+', name), 'unsupported schema object')
        out.execute(sql)
    out.execute('insert into alembic_version values (?)', ('5e7a2c9d4b13',))
    src.row_factory = sqlite3.Row
    users = list(src.execute('select id,email,role,created_at,updated_at,last_active_at from user'))
    owners = set()
    for user in users:
        old = user['email'].casefold()
        if old not in emails:
            continue
        new = emails[old]
        uid = user['id']
        check(uid and user['role'] == 'user', 'ordinary users only')
        for table in ('user', 'auth'):
            ids = [r[0] for r in src.execute(f'select id from {table} where lower(email) in (?,?)', (old, new))]
            check(ids == [uid], 'ambiguous identity or target email collision')
        check(src.execute('select 1 from auth where id=? and lower(email)=? and active=1', (uid, old)).fetchone(),
              'inactive or mismatched identity')
        owners.add(uid)
        out.execute("""insert into user(id,email,name,role,created_at,updated_at,last_active_at,profile_image_url)
            values (?,?,?,'user',?,?,?,'/user.png')""", (uid, new, new, *user[3:]))
        out.execute("insert into auth(id,email,password,active) values (?,?, '!',1)", (uid, new))
    check(len(owners) == len(emails), 'unresolved mapping')
    assets = {}
    files = {}
    paths = set()
    for row in src.execute('select id,path from file where path is not null'):
        name = Path(row['path']).name.casefold()
        check(name not in paths, 'ambiguous upload path')
        paths.add(name)
    for row in src.execute('select * from file'):
        if row['user_id'] not in owners:
            continue
        path = Path(row['path'])
        check(path.parent.name == 'uploads' and path.name not in ('', '.', '..') and ':' not in path.name,
              'expected a local upload')
        rel = Path('uploads') / path.name
        original = regular(root / rel)
        sha = digest(original)
        check(row['id'] and sha == json.loads(row['meta'])['file_hash'] and rel not in assets, 'upload hash or path conflict')
        assets[rel] = sha
        files[row['id']] = row['user_id']
        copy_row(out, 'file', dict(row, path=str(destination / rel)))
    chats = {}
    for row in src.execute('select * from chat'):
        if row['user_id'] in owners:
            check(not row['share_id'] and not row['folder_id'], 'shared or folder history requires separate review')
            chats[row['id']] = row['user_id']
            references(json.loads(row['chat']), row['user_id'], files)
            copy_row(out, 'chat', dict(row))
    for table in ('chat_message', 'chat_file'):
        for row in src.execute(f'select * from {table}'):
            owner = row['user_id']
            if row['chat_id'] not in chats and owner not in owners:
                continue
            check(owner in owners and chats.get(row['chat_id']) == owner, 'missing or foreign chat')
            if table == 'chat_message':
                references({'files': json.loads(row['files'] or '[]')}, owner, files)
                data = json.loads(row['data'] or '{}') or {}
                check(data.get('parentId', row['parent_id']) == row['parent_id'] and
                      data.get('files', json.loads(row['files'] or 'null')) == json.loads(row['files'] or 'null') and
                      not set(data).intersection({'userId', 'user_id', 'role', 'id'}),
                      'ambiguous message fields')
                for key in ('data', 'output', 'meta', 'content', 'sources', 'embeds'):
                    if row[key]:
                        references(json.loads(row[key]), owner, files)
            else:
                check(files.get(row['file_id']) == owner, 'invalid chat_file owner')
            copy_row(out, table, dict(row))
    for chat, current in out.execute('select id,current_message_id from chat'):
        parents = {}
        for stored, parent in out.execute('select id,parent_id from chat_message where chat_id=?', (chat,)):
            # WebUI stores composite row IDs but parent/current/file references are local IDs.
            mid = stored.removeprefix(chat + '-')
            check(mid and mid not in parents, 'ambiguous message ID')
            parents[mid] = parent
        check(current is None or current in parents, 'missing current message')
        for (mid,) in out.execute('select message_id from chat_file where chat_id=?', (chat,)):
            check(mid is None or mid in parents, 'missing attachment message')
        seen = set()
        for mid in parents:
            chain = set()
            while mid is not None and mid not in seen:
                check(mid in parents and mid not in chain, 'invalid parent chain')
                chain.add(mid)
                mid = parents[mid]
            seen.update(chain)
    claims = root / 'webchat-edit-claims'
    check(claims.resolve() == claims, 'unsafe claims path')
    if claims.exists():
        for path in claims.iterdir():
            check(re.fullmatch('[0-9a-f]{64}', path.name), 'unexpected claim')
            assets[path.relative_to(root)] = digest(regular(path))
    out.commit()
    return assets, len(users) - len(owners)


def verify(expected, target, assets):
    with closing(snapshot(target)) as db:
        check(schema(expected) == schema(db), 'schema mismatch')
        for kind, table, _ in schema(expected):
            if kind == 'table':
                query = f'select * from "{table}" order by rowid'
                check(expected.execute(query).fetchall() == db.execute(query).fetchall(), 'row mismatch in ' + table)
    for rel, sha in assets.items():
        check(digest(regular(target / rel)) == sha, 'file verification failed')
    allowed = set(assets) | {Path('webui.db')} | {rel.parent for rel in assets}
    check(all(p.relative_to(target) in allowed for p in target.rglob('*')), 'unexpected target data')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ('source-data-dir', 'target-data-dir', 'user-map'):
        parser.add_argument('--' + name, type=Path, required=True)
    mode = parser.add_mutually_exclusive_group()
    for name in ('dry-run', 'apply', 'verify'):
        mode.add_argument('--' + name, action='store_true')
    args = parser.parse_args()
    root = args.source_data_dir.resolve(strict=True)
    target = args.target_data_dir.resolve()
    check(not target.is_relative_to(root) and not root.is_relative_to(target), 'overlapping paths')
    emails = json.loads(args.user_map.read_text(encoding='utf-8'), object_pairs_hook=mapping)
    check(isinstance(emails, dict), 'expected JSON object')
    with closing(snapshot(root)) as src, closing(sqlite3.connect(':memory:')) as out:
        assets, skipped = build(src, out, root, target, emails)
        action = 'dry-run'
        if args.apply and not target.exists():
            target.mkdir(mode=0o700)
            for rel in assets:
                (target / rel.parent).mkdir(mode=0o700, exist_ok=True)
                with regular(root / rel).open('rb') as source, (target / rel).open('xb') as dest:
                    shutil.copyfileobj(source, dest)
            with closing(sqlite3.connect(target / 'webui.db')) as db:
                out.backup(db)
            action = 'created'
        if args.apply or args.verify:
            verify(out, target, assets)
            if action != 'created':
                action = 'verified'
        else:
            check(not target.exists(), 'target exists, use --verify')
        counts = {t: out.execute(f'select count(*) from {t}').fetchone()[0]
                  for t in ('user', 'chat', 'chat_message', 'chat_file', 'file')}
        print(json.dumps(dict(action=action, skipped_unmapped=skipped, claims=len(assets)-counts['file'],
                              source_sha256=digest(root / 'webui.db'), **counts)))


if __name__ == '__main__':
    try:
        main()
    except (ValueError, OSError, sqlite3.Error, AttributeError, KeyError, TypeError) as error:
        sys.exit(str(error) if type(error) is ValueError else 'migration rejected: ' + type(error).__name__)
