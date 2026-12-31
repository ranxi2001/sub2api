// Run the actual patched component branch against isolated stores and transport.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import ts from '../../../frontend/node_modules/typescript/lib/typescript.js'

const read = name => readFileSync(join(process.argv[2], 'src/lib/components/chat', name), 'utf8')
const chat = read('Chat.svelte')
const input = read('MessageInput.svelte')
const transpile = code => ts.transpileModule(code, {
  compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.CommonJS }
}).outputText
const refs = {}
Function('exports', transpile(read('referenceImages.ts')))(refs)
const { referenceImages } = refs
const file = id => ({ id, type: 'image' })
const messages = {
  q: { role: 'user', files: [file('original')] },
  a: { role: 'assistant', parentId: 'q', files: [file('answer')] },
  sibling: { role: 'assistant', parentId: 'q', files: [file('wrong')] },
  next: { role: 'user', parentId: 'a' }
}
assert.deepEqual(referenceImages({ messages }, 'next', '修改'), ['answer', 'original'])
assert.deepEqual(referenceImages({ messages }, 'next', '画一只猫'), [])
assert.throws(() => referenceImages({ messages }, 'next', '修改', 'sibling'))
assert.throws(() => referenceImages({ messages }, 'q', '修改', 'missing'))
messages.next.files = [file('fresh')]
assert.deepEqual(referenceImages({ messages }, 'next', '修改'), ['fresh'])
messages.next.files = [{ type: 'image', url: 'https://fixture.invalid/image.png' }]
assert.throws(() => referenceImages({ messages }, 'next', '修改'))
assert.throws(() => referenceImages({ messages: { q: {} } }, 'q', '修改'))
let parentId = 'q'
for (let i = 1; i <= 9; i++) {
  messages['a' + i] = { role: 'assistant', parentId, files: [{ ...file('out' + i), reference_edit: true }] }
  parentId = 'q' + i
  messages[parentId] = { role: 'user', parentId: 'a' + i }
}
assert.deepEqual(referenceImages({ messages }, 'q8', '修改'), ['out8', 'original'])
assert.deepEqual(referenceImages({ messages }, 'q9', '修改'), ['out9'])
assert.match(input, /disabled=\{loadingMedia \|\| !showImageGenerationButton\}/)
for (const size of ['1024x1024', '1024x1536', '1536x1024']) assert.ok(input.includes(size))
assert.ok(input.includes('视频生成暂未开放'))
const start = chat.indexOf('if (imageGenerationEnabled || videoGenerationEnabled) {', chat.indexOf('let submittedTaskIds:'))
const end = chat.indexOf('if (primaryModel && primaryResponseMessageId)', start)
assert.ok(start > 0 && end > start)
const run = Function('scope', 'with(scope){return (' + transpile('async function submit(){' +
  chat.slice(start, end) + '}').trim() + ')()}')
async function scenario({ edit = false, video = false, status = 200, timeout = false, change = '', check = 200 } = {}) {
  const calls = [], saves = []
  const response = { role: 'assistant', parentId: 'q', done: false }
  const target = { currentId: 'a', messages: { a: response, q: { role: 'user', content: '画猫', files: edit ? [file('original')] : [] } } }
  const scope = {
    imageGenerationEnabled: true, videoGenerationEnabled: video, generatingMedia: false,
    primaryResponseMessageId: 'a', target, parentId: 'q', history: target, isShared: false,
    selectedImageModelId: 'sub2api-webchat-image:gpt-image-2', primaryModelId: 'vision',
    sub2Route: { selected: { model: 'vision', group_id: 1 } }, queued: false,
    _chatId: 'chat', $chatId: 'chat', $temporaryChat: false, autoScroll: false,
    $config: { features: { enable_image_generation: true } }, localStorage: { token: 'fixture' },
    mediaOptions: { imageSize: '1024x1536' }, referenceImages, regenerationPrompt: null,
    regenerationMessageId: null, IMAGES_API_BASE_URL: '/chat/api/v1/images',
    saveChatHandler: async id => saves.push([id, response.done]),
    getWorkspace: () => ({
      current: () => true,
      send: async (url, init) => {
        calls.push([url, init.body && JSON.parse(init.body)])
        if (url.endsWith('preflight')) {
          if (change === 'preflight') scope.$chatId = 'other'
          return Response.json({ ready: true, image_route: { group_id: '8' } }, { status: check })
        }
        if (change === 'write') scope.$chatId = 'other'
        if (timeout) throw new Error('timeout')
        return Response.json([{ id: 'result', ...(edit && { image_model: 'gpt-image-2', vision_model: 'vision' }) }], { status })
      }
    })
  }
  await run(scope)
  return { calls, saves, response }
}
const plain = await scenario()
assert.equal(plain.calls.length, 1)
assert.equal(plain.calls[0][0], '/chat/api/v1/images/generations')
assert.equal(plain.calls[0][1].size, '1024x1536')
const edit = await scenario({ edit: true })
assert.deepEqual(edit.saves, [['chat', false], ['chat', true]])
assert.deepEqual(edit.calls.map(([url]) => url.split('/').at(-1)), ['preflight', 'chat-edit'])
assert.deepEqual(edit.calls[1][1].refs, ['original'])
assert.equal(edit.calls[1][1].sub2_route.model, 'vision')
assert.equal(edit.response.modelName, 'vision（识题） → gpt-image-2（绘图）')
assert.equal((await scenario({ video: true })).calls.length, 0)
assert.equal((await scenario({ edit: true, change: 'preflight' })).calls.length, 1)
assert.deepEqual((await scenario({ edit: true, change: 'write' })).saves, [['chat', false]])
for (const check of [401, 403, 429, 503]) assert.equal((await scenario({ edit: true, check })).calls.length, 1)
for (const failure of [{ status: 503 }, { timeout: true }]) {
  for (const edit of [false, true]) {
    const failed = await scenario({ edit, ...failure })
    assert.ok(failed.response.error)
    assert.equal(failed.calls.length, edit ? 2 : 1)
  }
}
console.log('PASS referenceImages, Chat media writes, preflight, isolation, labels, video and no retry')
