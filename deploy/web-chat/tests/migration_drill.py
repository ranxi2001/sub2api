"""Run with owenv Python and a disposable patched Open WebUI tree as argument."""
import asyncio
from contextlib import closing
import hashlib
import json
import os
from pathlib import Path
import secrets
import shutil
import sqlite3
import subprocess
import sys
import tempfile

from PIL import Image

script = Path(__file__).resolve()
ui = Path(sys.argv[1]).resolve()
if not __debug__:
    sys.exit('run without -O')


def sha(data):
    return hashlib.sha256(data).hexdigest()


def manifest(root):
    return {p.relative_to(root): sha(p.read_bytes()) for p in root.rglob('*') if p.is_file()}


def configure(root):
    sys.path.insert(0, str(ui / 'backend'))
    os.environ.update(DATA_DIR=str(root), DATABASE_URL='sqlite:///' + (root / 'webui.db').as_posix(),
                      WEBUI_SECRET_KEY=secrets.token_hex(32), OFFLINE_MODE='true', USE_SLIM_DOCKER='true',
                      ENABLE_VERSION_UPDATE_CHECK='false', DO_NOT_TRACK='1', GLOBAL_LOG_LEVEL='ERROR',
                      WEB_CHAT_MEDIA_ENABLED='true')


def seed(root):
    configure(root)
    import open_webui.config  # Runs the pinned Alembic migrations.
    uploads = root / 'uploads'
    uploads.mkdir(exist_ok=True)
    with closing(sqlite3.connect(root / 'webui.db')) as db:
        assert db.execute('select * from alembic_version').fetchall() == [('5e7a2c9d4b13',)]
        for uid, email in [('alice', 'user@example.invalid'), ('bob', 'skip@example.invalid')]:
            db.execute("insert into user(id,name,email,role,created_at,updated_at,last_active_at) values (?,?,?,'user',1,1,1)",
                       (uid, uid, email))
            db.execute("insert into auth(id,email,password,active) values (?,?,'synthetic',1)", (uid, email))
            db.execute("""insert into chat(id,user_id,title,chat,meta,created_at,updated_at,current_message_id,archived)
                values (?,?,?,'{}','{}',1,1,?,0)""", (uid, uid, uid, uid+'4'))
            for i in range(1, 5):
                mid = uid + str(i)
                files = []
                if i <= 2:
                    path = uploads / (mid + '.png')
                    Image.new('RGB', (16, 16), (i, len(uid), 255)).save(path)
                    meta = json.dumps(dict(file_hash=sha(path.read_bytes()), content_type='image/png'))
                    db.execute('insert into file(id,user_id,filename,path,meta,created_at,updated_at) values (?,?,?,?,?,1,1)',
                               (mid, uid, path.name, str(path), meta))
                    files = [dict(id=mid, type='image')]
                db.execute("""insert into chat_message(id,user_id,chat_id,role,parent_id,content,files,done,created_at,updated_at)
                    values (?,?,?,?,?,?,?,?,1,1)""", (uid + '-' + mid, uid, uid, 'user' if i % 2 else 'assistant',
                    uid + str(i-1) if i > 1 else None, json.dumps('adjust'), json.dumps(files), int(i < 4)))
                if files:
                    db.execute("""insert into chat_file(id,user_id,chat_id,file_id,message_id,created_at,updated_at)
                        values (?,?,?,?,?,1,1)""", (mid, uid, uid, mid, mid))
        db.commit()
        db.execute('pragma wal_checkpoint(truncate)')
    claims = root / 'webchat-edit-claims'
    claims.mkdir()
    (claims / sha(b'alice/alice/alice4')).touch()


async def probe(root):
    configure(root)
    from fastapi import HTTPException
    from open_webui.routers import images
    from open_webui.models.auths import Auths
    from open_webui.internal.db import async_engine
    user = await Auths.authenticate_user_by_email('u42@chat.example.com')
    assert user.id == 'alice' and user.role == 'user'
    chat = await images.Chats.get_chat_by_id_and_user_id('alice', user.id)
    form = images.ReferenceEdit(chat_id='alice', message_id='alice3', response_id='alice4',
                                refs=['alice2', 'alice1'], prompt='adjust', image_route={},
                                sub2_route={}, vision='unused', model='unused')
    assert images._branch(chat.chat['history'], form) == 'adjust'
    for fid in form.refs:
        file = await images.Files.get_file_by_id_and_user_id(fid, user.id)
        data, mime, _ = images._local_picture(file)
        assert mime == 'image/png' and data == (root / 'uploads' / (fid+'.png')).read_bytes()
        assert await images.Files.get_file_by_id_and_user_id(fid, 'bob') is None
    try:
        images._claim(user.id, form)
    except HTTPException as error:
        assert error.status_code == 409
    else:
        raise AssertionError('duplicate accepted')
    await async_engine.dispose()
    print('PASS trusted login, parent chain, two PNGs, foreign owner denied, duplicate 409')


def drill(tmp):
    source, target, mapping = tmp / 'old', tmp / 'new', tmp / 'map.json'
    source.mkdir()
    main = tmp / 'synthetic-main.db'
    with closing(sqlite3.connect(main)) as db:
        db.executescript("""create table keys(id,owner,permission);
            insert into keys values ('fixture',42,'read');
            create table ledger(uid,amount);
            insert into ledger values (42,7);""")
    baseline = sha(main.read_bytes())
    mapping.write_text('{"user@example.invalid":42}')
    child = [sys.executable, str(script), str(ui)]
    child_env = dict(os.environ, WEB_CHAT_DRILL_ROOT=str(tmp))
    subprocess.run(child + ['seed', str(source)], check=True, env=child_env)
    before = manifest(source)

    def run(flag, src=source, dst=target, fail=False):
        result = subprocess.run([sys.executable, str(script.parents[1] / 'migrate_history.py'),
                                 '--source-data-dir', str(src), '--target-data-dir', str(dst),
                                 '--user-map', str(mapping), flag], capture_output=True, text=True)
        assert sha(main.read_bytes()) == baseline and manifest(source) == before
        if fail:
            assert result.returncode and 'Traceback' not in result.stderr, result
            return
        assert result.returncode == 0, result.stderr
        report = json.loads(result.stdout)
        assert [report[k] for k in ('user', 'skipped_unmapped', 'chat', 'chat_message', 'file', 'chat_file', 'claims')] == [
            1, 1, 1, 4, 2, 2, 1]
        print(result.stdout.strip(), flush=True)

    run('--dry-run')
    assert not target.exists()
    run('--apply', dst=source, fail=True)
    run('--apply', dst=source / 'nested', fail=True)
    for i, sql in enumerate([
        "update user set email='u42@chat.example.com' where id='bob'",
        "update chat set share_id='shared' where id='alice'",
        "update chat set folder_id='folder' where id='alice'",
        "update user set role='admin' where id='alice'",
        """update chat_message set files='[{"id":"bob1"}]' where id='alice-alice1'""",
        "update chat_message set parent_id='alice4' where id='alice-alice1'",
    ]):
        bad = shutil.copytree(source, tmp / str(i))
        with closing(sqlite3.connect(bad / 'webui.db')) as db:
            db.execute(sql)
            db.commit()
        run('--apply', src=bad, fail=True)
        assert not target.exists()
    run('--apply')
    after = manifest(target)
    run('--apply')
    run('--verify')
    assert manifest(target) == after
    for rel in after:
        if rel.parts[0] in ('uploads', 'webchat-edit-claims'):
            assert before[rel] == after[rel]
    with closing(sqlite3.connect((target / 'webui.db').as_uri()+'?immutable=1', uri=True)) as db:
        assert db.execute('select id,email,role from user').fetchall() == [('alice', 'u42@chat.example.com', 'user')]
        assert db.execute('select email,password from auth').fetchall() == [('u42@chat.example.com', '!')]
        assert db.execute('select distinct user_id from file').fetchall() == [('alice',)]
    claim = target / 'webchat-edit-claims' / sha(b'alice/alice/alice4')
    claim.write_bytes(b'bad')
    run('--verify', fail=True)
    claim.write_bytes(b'')
    # Tamper in place to isolate the byte check from absolute path validation.
    png = target / 'uploads/alice1.png'
    png.write_bytes(b'bad')
    run('--apply', fail=True)
    assert png.read_bytes() == b'bad'
    png.write_bytes((source / 'uploads/alice1.png').read_bytes())
    subprocess.run(child + ['probe', str(target)], check=True, env=child_env)
    assert before == manifest(source) and sha(main.read_bytes()) == baseline
    print('PASS rollback:', len(before), 'source files unchanged, synthetic keys/permissions/ledger unchanged')


if len(sys.argv) == 2:
    with tempfile.TemporaryDirectory() as temp:
        drill(Path(temp).resolve())
elif Path(sys.argv[3]).resolve().parent != Path(os.environ['WEB_CHAT_DRILL_ROOT']).resolve():
    sys.exit('invalid test sandbox')
elif sys.argv[2] == 'seed':
    seed(Path(sys.argv[3]))
else:
    asyncio.run(probe(Path(sys.argv[3])))
