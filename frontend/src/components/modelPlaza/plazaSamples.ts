import type { PlazaAPI } from '@/api/modelPlaza'

export const sampleLanguages = ['curl', 'python', 'javascript'] as const
export type SampleLanguage = typeof sampleLanguages[number]

export interface SampleRequest {
  api: PlazaAPI
  /** Site address without /v1 or a trailing slash. */
  root: string
  model: string
  platform: string
  stream: boolean
  prompt: string
  /** The Gemini API returns pictures only when they are asked for. */
  imageOutput?: boolean
}

/** Replaced by the visitor. A real key is never put into a sample. */
export const sampleKey = 'YOUR_API_KEY'

const paths: Record<PlazaAPI, string> = {
  chat: '/v1/chat/completions',
  responses: '/v1/responses',
  messages: '/v1/messages',
  gemini: '/v1beta/models/{model}:generateContent',
  images: '/v1/images/generations',
  image_edits: '/v1/images/edits',
  videos: '/v1/videos',
  seedance: '/v1/contents/generations/tasks',
  embeddings: '/v1/embeddings',
  systemone: '/v1/systemone'
}

export const plazaAPIs = Object.keys(paths)
export const isPlazaAPI = (value: string): value is PlazaAPI => Object.prototype.hasOwnProperty.call(paths, value)
export const apiPath = (api: PlazaAPI) => paths[api]
export const canStream = (api: PlazaAPI) => ['chat', 'responses', 'messages', 'gemini'].includes(api)

/** The configured address can be the site root, or already end in an API version. */
export function siteRoot(configured: string | undefined, origin: string): string {
  return (configured?.trim() || origin).replace(/\/+$/, '').replace(/\/v1(?:beta)?$/, '')
}

export function requestUrl({ api, root, model, stream }: SampleRequest): string {
  if (api !== 'gemini') return root + paths[api]
  // A slash in a model ID must not become a path separator.
  return `${root}/v1beta/models/${encodeURIComponent(model)}:${stream ? 'streamGenerateContent?alt=sse' : 'generateContent'}`
}

function videoBody({ platform, model, prompt }: SampleRequest) {
  if (platform === 'minimax') return { model, prompt, seconds: '5', size: '1344x768' }
  if (platform === 'qwen') return { model, prompt, seconds: 5, resolution: '720p', aspect_ratio: '16:9' }
  if (platform === 'grok') return { model, prompt, duration: 5, resolution: '720p', aspect_ratio: '16:9' }
  return { model, prompt, seconds: 5, size: '1280x720' }
}

export function requestBody(request: SampleRequest): Record<string, unknown> {
  const { api, model, prompt, stream } = request
  const streaming = stream && canStream(api) ? { stream: true } : {}
  switch (api) {
    case 'chat': return { model, messages: [{ role: 'user', content: prompt }], ...streaming }
    case 'responses': return { model, input: prompt, ...streaming }
    case 'messages': return { model, max_tokens: 1024, messages: [{ role: 'user', content: prompt }], ...streaming }
    case 'gemini': return {
      contents: [{ role: 'user', parts: [{ text: prompt }] }],
      ...(request.imageOutput ? { generationConfig: { responseModalities: ['TEXT', 'IMAGE'] } } : {})
    }
    case 'images': return { model, prompt, size: '1024x1024' }
    case 'image_edits': return { model, prompt }
    case 'videos': return videoBody(request)
    case 'seedance': return { model, content: [{ type: 'text', text: prompt }], duration: 5, resolution: '720p', ratio: '16:9' }
    case 'embeddings': return { model, input: prompt }
    case 'systemone': return { model, state: prompt, questions: { safety: { type: 'noul' } } }
  }
}

const shell = (value: string) => `'${value.replace(/'/g, `'\\''`)}'`
const json = (value: unknown) => JSON.stringify(value, null, 2)
// JSON strings are also valid Python and JavaScript strings.
const quote = (value: string) => JSON.stringify(value)
const indentTail = (text: string, by: string) => text.replace(/\n/g, '\n' + by)

/** Python literal of a JSON value. */
function python(value: unknown, by = ''): string {
  if (value === true) return 'True'
  if (value === false) return 'False'
  if (value === null || typeof value !== 'object') return JSON.stringify(value)
  const inner = by + '    '
  if (Array.isArray(value)) return value.length ? `[${value.map(item => python(item, by)).join(', ')}]` : '[]'
  const rows = Object.entries(value).map(([key, item]) => `${inner}${quote(key)}: ${python(item, inner)},`)
  return `{\n${rows.join('\n')}\n${by}}`
}

function authHeader(api: PlazaAPI): string[] {
  if (api === 'messages') return ['x-api-key: ' + sampleKey, 'anthropic-version: 2023-06-01']
  if (api === 'gemini') return ['x-goog-api-key: ' + sampleKey]
  return ['Authorization: Bearer ' + sampleKey]
}

function curl(request: SampleRequest): string {
  const { api, stream } = request
  const url = requestUrl(request)
  const lines = [`curl ${stream && canStream(api) ? '-N ' : ''}${shell(url)}`, ...authHeader(api).map(header => `  -H ${shell(header)}`)]
  if (api === 'image_edits') {
    // --form-string sends the text as it is; -F would read a value that starts with @ from a file.
    for (const [key, value] of Object.entries(requestBody(request))) lines.push(`  --form-string ${shell(`${key}=${value}`)}`)
    lines.push('  -F image=@input.png')
    return lines.join(' \\\n')
  }
  lines.push("  -H 'Content-Type: application/json'", `  -d ${shell(json(requestBody(request)))}`)
  const code = lines.join(' \\\n')
  if (api !== 'videos' && api !== 'seedance') return code
  return `${code}\n\ncurl ${shell(url + '/TASK_ID')} \\\n  -H ${shell(authHeader(api)[0])}`
}

function pythonSample(request: SampleRequest): string {
  const { api, root, model, prompt, stream } = request
  const openai = ['from openai import OpenAI', '', `client = OpenAI(base_url=${quote(root + '/v1')}, api_key=${quote(sampleKey)})`, '']
  switch (api) {
    case 'chat': return [
      ...openai, `${stream ? 'stream' : 'response'} = client.chat.completions.create(`,
      `    model=${quote(model)},`, `    messages=[{"role": "user", "content": ${quote(prompt)}}],`,
      ...(stream ? ['    stream=True,', ')', 'for chunk in stream:', '    if chunk.choices:', '        print(chunk.choices[0].delta.content or "", end="", flush=True)']
        : [')', 'print(response.choices[0].message.content)'])
    ].join('\n')
    case 'responses': return [
      ...openai, `${stream ? 'stream' : 'response'} = client.responses.create(`,
      `    model=${quote(model)},`, `    input=${quote(prompt)},`,
      ...(stream ? ['    stream=True,', ')', 'for event in stream:', '    if event.type == "response.output_text.delta":', '        print(event.delta, end="", flush=True)']
        : [')', 'print(response.output_text)'])
    ].join('\n')
    case 'messages': return [
      'from anthropic import Anthropic', '', `client = Anthropic(base_url=${quote(root)}, api_key=${quote(sampleKey)})`, '',
      ...(stream ? ['with client.messages.stream('] : ['message = client.messages.create(']),
      `    model=${quote(model)},`, '    max_tokens=1024,', `    messages=[{"role": "user", "content": ${quote(prompt)}}],`,
      ...(stream ? [') as stream:', '    for text in stream.text_stream:', '        print(text, end="", flush=True)']
        : [')', 'print("".join(block.text for block in message.content if block.type == "text"))'])
    ].join('\n')
    case 'gemini': return [
      'from google import genai', ...(request.imageOutput ? ['from google.genai import types'] : []), '',
      'client = genai.Client(', `    api_key=${quote(sampleKey)},`, `    http_options={"base_url": ${quote(root)}, "api_version": "v1beta"},`, ')', '',
      `${stream ? 'stream' : 'response'} = client.models.generate_content${stream ? '_stream' : ''}(`,
      `    model=${quote(model)},`, `    contents=${quote(prompt)},`,
      ...(request.imageOutput ? ['    config=types.GenerateContentConfig(response_modalities=["TEXT", "IMAGE"]),'] : []), ')',
      ...(request.imageOutput ? [
        ...(stream ? ['for response in stream:'] : []),
        ...['for part in response.candidates[0].content.parts:', '    if part.inline_data:', '        with open("output.png", "wb") as file:', '            file.write(part.inline_data.data)']
          .map(line => (stream ? '    ' : '') + line)
      ] : stream ? ['for chunk in stream:', '    print(chunk.text or "", end="", flush=True)'] : ['print(response.text)'])
    ].join('\n')
    case 'images':
    case 'image_edits': return [
      'import base64', ...openai, `result = client.images.${api === 'images' ? 'generate' : 'edit'}(`,
      `    model=${quote(model)},`, `    prompt=${quote(prompt)},`,
      api === 'images' ? '    size="1024x1024",' : '    image=open("input.png", "rb"),', ')',
      'with open("output.png", "wb") as file:', '    file.write(base64.b64decode(result.data[0].b64_json))'
    ].join('\n')
    case 'embeddings': return [
      ...openai, `result = client.embeddings.create(model=${quote(model)}, input=${quote(prompt)})`, 'print(len(result.data[0].embedding))'
    ].join('\n')
    default: {
      const create = [
        'import requests', '', `url = ${quote(requestUrl(request))}`, `headers = {"Authorization": ${quote('Bearer ' + sampleKey)}}`, '',
        `response = requests.post(url, headers=headers, json=${python(requestBody(request))}, timeout=60)`, 'response.raise_for_status()'
      ]
      if (api === 'systemone') return [...create, 'print(response.json())'].join('\n')
      return [
        ...create, 'task_id = response.json()["id"]', '',
        'status = requests.get(f"{url}/{task_id}", headers=headers, timeout=60)', 'print(status.json())'
      ].join('\n')
    }
  }
}

function javascriptSample(request: SampleRequest): string {
  const { api, root, model, prompt, stream } = request
  const openai = ["import OpenAI from 'openai'", '', `const client = new OpenAI({ baseURL: ${quote(root + '/v1')}, apiKey: ${quote(sampleKey)} })`, '']
  const body = json(requestBody(request))
  switch (api) {
    case 'chat': return [
      ...openai, `const ${stream ? 'stream' : 'response'} = await client.chat.completions.create(${body})`,
      ...(stream ? ['for await (const chunk of stream) {', "  process.stdout.write(chunk.choices[0]?.delta?.content ?? '')", '}']
        : ['console.log(response.choices[0].message.content)'])
    ].join('\n')
    case 'responses': return [
      ...openai, `const ${stream ? 'stream' : 'response'} = await client.responses.create(${body})`,
      ...(stream ? ['for await (const event of stream) {', "  if (event.type === 'response.output_text.delta') process.stdout.write(event.delta)", '}']
        : ['console.log(response.output_text)'])
    ].join('\n')
    case 'messages': return [
      "import Anthropic from '@anthropic-ai/sdk'", '', `const client = new Anthropic({ baseURL: ${quote(root)}, apiKey: ${quote(sampleKey)} })`, '',
      `const ${stream ? 'stream' : 'message'} = await client.messages.create(${body})`,
      ...(stream ? ['for await (const event of stream) {', "  if (event.type === 'content_block_delta' && event.delta.type === 'text_delta') process.stdout.write(event.delta.text)", '}']
        : ["for (const block of message.content) if (block.type === 'text') console.log(block.text)"])
    ].join('\n')
    case 'gemini': return [
      "import { GoogleGenAI } from '@google/genai'", ...(request.imageOutput ? ["import { writeFile } from 'node:fs/promises'"] : []), '',
      `const ai = new GoogleGenAI({ apiKey: ${quote(sampleKey)}, httpOptions: { baseUrl: ${quote(root)}, apiVersion: 'v1beta' } })`, '',
      `const ${stream ? 'stream' : 'response'} = await ai.models.generateContent${stream ? 'Stream' : ''}({`,
      `  model: ${quote(model)},`, `  contents: ${quote(prompt)}${request.imageOutput ? ',' : ''}`,
      ...(request.imageOutput ? ["  config: { responseModalities: ['TEXT', 'IMAGE'] }"] : []), '})',
      ...(request.imageOutput ? [
        ...(stream ? ['for await (const response of stream) {'] : []),
        ...['for (const part of response.candidates?.[0]?.content?.parts ?? []) {', "  if (part.inlineData) await writeFile('output.png', Buffer.from(part.inlineData.data, 'base64'))", '}']
          .map(line => (stream ? '  ' : '') + line),
        ...(stream ? ['}'] : [])
      ] : stream ? ['for await (const chunk of stream) {', "  process.stdout.write(chunk.text ?? '')", '}'] : ['console.log(response.text)'])
    ].join('\n')
    case 'images':
    case 'image_edits': return [
      `import ${api === 'images' ? '{ writeFile }' : '{ createReadStream }'} from 'node:fs${api === 'images' ? '/promises' : ''}'`,
      ...(api === 'images' ? [] : ["import { writeFile } from 'node:fs/promises'"]), ...openai,
      `const result = await client.images.${api === 'images' ? 'generate' : 'edit'}({`,
      `  model: ${quote(model)},`, `  prompt: ${quote(prompt)},`,
      api === 'images' ? "  size: '1024x1024'" : "  image: createReadStream('input.png')", '})',
      "await writeFile('output.png', Buffer.from(result.data[0].b64_json, 'base64'))"
    ].join('\n')
    case 'embeddings': return [
      ...openai, `const result = await client.embeddings.create(${body})`, 'console.log(result.data[0].embedding.length)'
    ].join('\n')
    default: {
      const create = [
        `const url = ${quote(requestUrl(request))}`, `const headers = { Authorization: ${quote('Bearer ' + sampleKey)}, 'Content-Type': 'application/json' }`, '',
        'const response = await fetch(url, {', "  method: 'POST',", '  headers,', `  body: JSON.stringify(${indentTail(json(requestBody(request)), '  ')})`, '})',
        'if (!response.ok) throw new Error(await response.text())'
      ]
      if (api === 'systemone') return [...create, 'console.log(await response.json())'].join('\n')
      return [
        ...create, 'const { id } = await response.json()', '',
        'const status = await fetch(`${url}/${id}`, { headers })', 'console.log(await status.json())'
      ].join('\n')
    }
  }
}

export function buildSample(language: SampleLanguage, request: SampleRequest): string {
  if (language === 'python') return pythonSample(request)
  return language === 'javascript' ? javascriptSample(request) : curl(request)
}
