"""Run in a disposable process with the pinned WebUI Slim dependencies."""
import asyncio
import hashlib
import base64
import os
import secrets
import sys
import tempfile
import unittest
from contextlib import asynccontextmanager, ExitStack
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

from fastapi import HTTPException
from PIL import Image

root = Path(sys.argv.pop(1)).resolve()
sys.path.insert(0, str(root / 'backend'))
sandbox = tempfile.TemporaryDirectory()
os.environ.update(
    WEB_CHAT_MEDIA_ENABLED='true',
    DATA_DIR=sandbox.name,
    DATABASE_URL='sqlite:///' + (Path(sandbox.name) / 'test.db').as_posix(),
    WEBUI_SECRET_KEY=secrets.token_hex(32),
    OFFLINE_MODE='true',
    USE_SLIM_DOCKER='true',
    ENABLE_VERSION_UPDATE_CHECK='false',
    DO_NOT_TRACK='1',
    GLOBAL_LOG_LEVEL='ERROR',
)

from open_webui.routers import images
from open_webui.utils.images import connections


class Reply:
    def __init__(self, status, data=None):
        self.headers = {'X-WebChat-Group': '8', 'X-WebChat-Rate': '0'}
        self.status = status
        self.ok = status < 400
        self.data = data

    async def __aenter__(self):
        return self

    async def __aexit__(self, *args):
        pass

    async def json(self, **kwargs):
        return self.data


class EditTests(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.user = SimpleNamespace(id='fixture', name='demo', email='demo@example.invalid', role='user')
        self.request = SimpleNamespace(headers={
            'x-sub2-email': self.user.email,
        })
        self.directory = 'http://fixture.invalid/api/v1/web-chat/media/v1'
        self.model = 'gpt-image-2'
        self.connection = {
            'id': 'sub2api-webchat-image', 'type': 'openai', 'url': self.directory,
            'key': secrets.token_hex(16), 'config': {'access_grants': [{'principal_type': 'user', 'principal_id': '*', 'permission': 'read'}],
            'capabilities': {'image_edit': True}},
        }
        self.form = images.ReferenceEdit(
            chat_id='chat', message_id='q', response_id=self.id(), refs=['file'],
            prompt='调整色彩', model='sub2api-webchat-image:gpt-image-2', image_route={'group_id': '8', 'rate_multiplier': '0'},
            vision='unused', sub2_route={'model': 'unused'},
        )
        self.history = {'currentId': self.id(), 'messages': {
            'q': {'role': 'user', 'content': self.form.prompt, 'files': [{'type': 'image', 'id': 'file'}]},
            self.id(): {'role': 'assistant', 'parentId': 'q', 'done': False},
        }}
        path = Path(sandbox.name) / 'uploads' / 'fixture.png'
        path.parent.mkdir(exist_ok=True)
        Image.new('RGB', (16, 16), 'blue').save(path)
        self.path = path
        self.output = base64.b64encode(path.read_bytes()).decode()
        self.checked = self.submitted = 0
        self.check_status, self.edit_status = 204, 200
        self.listed = []
        self.patches = ExitStack()
        self.addCleanup(self.patches.close)
        for obj, name, value in [
            (connections.Config, 'get', [self.connection]),
            (connections.Groups, 'get_groups_by_member_id', []),
            (connections, 'get_session', self),
            (images, 'get_session', self),
            (images, 'has_permission', True),
            (images, 'get_image_config', SimpleNamespace(ENABLE_IMAGE_EDIT=True, ENABLE_IMAGE_GENERATION=True, USER_PERMISSIONS={})),
            (images.Chats, 'get_chat_by_id_and_user_id', SimpleNamespace(chat={'history': self.history})),
            (images.Files, 'get_file_by_id_and_user_id', SimpleNamespace(path=path, meta={'file_hash': hashlib.sha256(path.read_bytes()).hexdigest()})),
            (images, 'upload_image', (None, {'id': 'result'})),
        ]:
            self.patches.enter_context(patch.object(obj, name, AsyncMock(return_value=value)))

        @asynccontextmanager
        async def output(*args):
            yield self.history['messages'][self.id()]

        self.patches.enter_context(patch.object(images.Chats, 'edit_message_output', output))

    def get(self, url, headers, **kwargs):
        self.assertEqual(headers['X-OpenWebUI-User-Email'], self.user.email)
        self.listed.append(url)
        if url == self.directory + '/models':
            return Reply(200, {'data': [{'id': self.model, 'group_id': 8, 'rate_multiplier': 0}]})
        self.assertEqual(url, self.directory + '/model/info')
        return Reply(200, {'data': [{
            'model_name': self.model, 'model_info': {'mode': 'image_generation'},
        }]})

    def post(self, url, headers, **kwargs):
        self.assertEqual(headers['X-OpenWebUI-User-Email'], self.user.email)
        self.assertFalse(kwargs['allow_redirects'])
        if url == self.directory + '/images/edits' + '/check':
            self.checked += 1
            return Reply(self.check_status)
        self.assertEqual(url, self.directory + '/images/edits')
        self.assertEqual(kwargs['params'], {'group_id': '8', 'rate_multiplier': '0'})
        self.assertEqual(kwargs['data']._fields[-1][-1], self.path.read_bytes())
        self.submitted += 1
        return Reply(self.edit_status, {'data': [{'b64_json': self.output}]})

    async def test_preflight_status_and_model_discovery(self):
        self.assertEqual(await images.check_edit_access(self.request, self.user), {'ready': True, 'image_route': self.form.image_route})
        self.assertEqual(self.listed, [self.directory + '/models', self.directory + '/model/info'])
        for status in [401, 403, 429, 503]:
            self.check_status = status
            with self.assertRaises(HTTPException) as caught:
                await images.check_edit_access(self.request, self.user)
            self.assertEqual(caught.exception.status_code, status)
        self.assertEqual((self.checked, self.submitted), (5, 0))

    async def test_duplicate_and_failed_claim(self):
        self.edit_status = 503
        for expected in [502, 409]:
            with self.assertRaises(HTTPException) as caught:
                await images.chat_edit(self.request, self.form, self.user)
            self.assertEqual(caught.exception.status_code, expected)
        self.assertEqual(self.submitted, 1)

    async def test_concurrent_reply(self):
        results = await asyncio.gather(*[
            images.chat_edit(self.request, self.form, self.user) for _ in range(2)
        ], return_exceptions=True)
        self.assertEqual([v.status_code for v in results if isinstance(v, HTTPException)], [409])
        self.assertEqual(self.submitted, 1)
        self.assertEqual(self.history['messages'][self.id()]['files'][0]['id'], 'result')


    async def test_changed_price(self):
        self.form.image_route['rate_multiplier'] = '2'
        with self.assertRaises(HTTPException) as caught:
            await images.chat_edit(self.request, self.form, self.user)
        self.assertEqual(caught.exception.status_code, 409)
        self.assertEqual(self.submitted, 0)

    async def test_generation(self):
        def post(url, json, headers, **kwargs):
            self.assertEqual(url, self.directory + '/images/generations')
            self.assertEqual(headers['X-OpenWebUI-User-Email'], self.user.email)
            self.assertFalse(kwargs['allow_redirects'])
            self.assertEqual((json['group_id'], json['rate_multiplier'], json['size']), (8, 0, '1024x1536'))
            self.submitted += 1
            return Reply(201, {'data': [{'b64_json': self.output, 'url': 'https://example.invalid/image'}]})
        self.post = post
        form = images.CreateImageForm(model=self.form.model, prompt='猫', size='1024x1536')
        with patch.object(images, 'get_image_data', AsyncMock(return_value=(self.path.read_bytes(), 'image/png'))) as read:
            result = await images.image_generations(self.request, form, user=self.user, strict=True)
            read.assert_awaited_once_with(self.output)
        self.assertEqual(result, [{'id': 'result'}])
        self.assertEqual(self.submitted, 1)

    async def test_wrong_owner(self):
        images.Files.get_file_by_id_and_user_id.return_value = None
        with self.assertRaises(HTTPException) as caught:
            await images.chat_edit(self.request, self.form, self.user)
        self.assertEqual(caught.exception.status_code, 403)
        self.assertEqual(self.submitted, 0)

    async def test_invalid_pixels_and_digest(self):
        self.path.write_bytes(b'not an image')
        for digest in ['bad', hashlib.sha256(self.path.read_bytes()).hexdigest()]:
            images.Files.get_file_by_id_and_user_id.return_value.meta['file_hash'] = digest
            with self.assertRaises(HTTPException) as caught:
                await images.chat_edit(self.request, self.form, self.user)
            self.assertEqual(caught.exception.status_code, 400)
        Image.new('1', (5001, 5000)).save(self.path)
        images.Files.get_file_by_id_and_user_id.return_value.meta['file_hash'] = hashlib.sha256(self.path.read_bytes()).hexdigest()
        with self.assertRaises(HTTPException) as caught:
            await images.chat_edit(self.request, self.form, self.user)
        self.assertEqual(caught.exception.status_code, 400)
        self.assertEqual(self.submitted, 0)

    async def test_unreadable(self):
        self.form.prompt = self.history['messages']['q']['content'] = '解题'
        with patch.object(images, '_selected_vision', AsyncMock()), patch.object(images, '_solve', AsyncMock(side_effect=ValueError)):
            with self.assertRaises(HTTPException) as caught:
                await images.chat_edit(self.request, self.form, self.user)
        self.assertEqual(caught.exception.status_code, 422)
        self.assertEqual(self.submitted, 0)

    async def test_two_steps(self):
        self.edit_status = 201
        self.form.prompt = self.history['messages']['q']['content'] = '解题'
        with patch.object(images, '_selected_vision', AsyncMock()), patch.object(images, '_solve', AsyncMock(return_value='答案')) as solve:
            result = await images.chat_edit(self.request, self.form, self.user)
            self.assertEqual(solve.await_args.args[-1], self.form.sub2_route)
        self.assertEqual(result[0]['vision_model'], 'unused')
        self.assertEqual(self.submitted, 1)

if __name__ == '__main__':
    unittest.main()
