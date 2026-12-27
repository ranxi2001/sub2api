import { describe, expect, it } from 'vitest'
import { apiExamples } from '../customApiExamples'
import { addToList, ApiProblem, fromApiDraft, pathOnly, removeFromList, suggestId, toApiDraft } from '../customApiDraft'
import { guessFields, jsonRows, parseJson, readPath } from '../jsonFields'
import { buildRules, changedLines, draftRule, guessKind, rewriteExamples, RewriteProblem } from '../rewriteDraft'

describe('JSON fields', () => {
  const answer = {
    code: 0,
    data: { task_id: 'task-1', status: 'done', videos: [{ url: 'https://example.com/1.mp4', seconds: '5s' }, { url: 'https://example.com/2.mp4', seconds: '3s' }] },
    'odd name': 1
  }

  it('reads paths the way the gateway does', () => {
    expect(readPath(answer, 'data.videos.0.url')).toBe('https://example.com/1.mp4')
    expect(readPath(answer, 'data.videos.#')).toBe(2)
    expect(readPath(answer, 'data.videos.#.seconds')).toEqual(['5s', '3s'])
    expect(readPath(answer, 'data.videos.9.url')).toBeUndefined()
    expect(readPath(answer, 'data.toString')).toBeUndefined()
  })

  it('lists every field and refuses names that a path cannot contain', () => {
    const rows = jsonRows(answer)
    expect(rows.find(row => row.path === 'data.videos')).toMatchObject({ kind: 'array', size: 2, depth: 1, pickable: true })
    expect(rows.find(row => row.key === 'odd name')).toMatchObject({ pickable: false })
    expect(jsonRows(Array.from({ length: 1000 }, (_, i) => i))).toHaveLength(300)
  })

  it('suggests the usual names only when the value fits', () => {
    expect(guessFields(answer, ['task_id', 'status', 'result', 'error', 'units'])).toEqual({
      task_id: 'data.task_id', status: 'data.status', result: 'data.videos.0.url', units: 'data.videos.0.seconds'
    })
    expect(guessFields({ message: 'ok', id: true, url: 'none' }, ['task_id', 'result', 'error'])).toEqual({})
    expect(guessFields({ usage: { prompt_tokens: 4, completion_tokens: 6, total_tokens: 10 } }, ['input', 'output', 'cached'])).toEqual({
      input: 'usage.prompt_tokens', output: 'usage.completion_tokens'
    })
    expect(parseJson('{oops')).toBeUndefined()
  })
})

describe('custom interface drafts', () => {
  const problemOf = (change: (draft: ReturnType<typeof toApiDraft>) => void) => {
    const draft = toApiDraft(apiExamples.seedance.api)
    change(draft)
    try {
      fromApiDraft(draft)
    } catch (error) {
      return error instanceof ApiProblem ? [error.section, error.field, error.code] : error
    }
  }

  it('keeps an interface as it is', () => {
    expect(JSON.parse(JSON.stringify(fromApiDraft(toApiDraft(apiExamples.seedance.api))))).toEqual({ ...apiExamples.seedance.api, headers: [] })
    const second = fromApiDraft(toApiDraft({ ...apiExamples.direct.api, id: 'x', name: 'X' }))
    expect(second).toMatchObject({ async: false, usage: { kind: 'units', unit: 'image', response_path: 'images.#', request_path: 'count', default: 1 } })
    expect(second.query).toBeUndefined()
  })

  it('names the field to correct', () => {
    expect(problemOf(() => undefined)).toBeUndefined()
    expect(problemOf(draft => { draft.name = ' ' })).toEqual(['basics', 'name', 'name'])
    expect(problemOf(draft => { draft.id = 'Has Space' })).toEqual(['basics', 'id', 'id'])
    expect(problemOf(draft => { draft.auth.in = 'query' })).toEqual(['basics', 'auth_name', 'auth_name'])
    expect(problemOf(draft => { draft.submit.path = 'videos' })).toEqual(['calls', 'submit', 'path'])
    expect(problemOf(draft => { draft.model_param = '' })).toEqual(['calls', 'model_param', 'model_param'])
    expect(problemOf(draft => { draft.query.path = '/tasks' })).toEqual(['calls', 'query', 'task_part'])
    expect(problemOf(draft => { draft.response.task_id = '' })).toEqual(['response', 'task_id', 'task_id'])
    expect(problemOf(draft => { draft.response.succeeded = '' })).toEqual(['response', 'succeeded', 'succeeded'])
    expect(problemOf(draft => { draft.response.failed = 'SUCCEEDED' })).toEqual(['response', 'failed', 'status_twice'])
    expect(problemOf(draft => { draft.usage.output_path = '' })).toEqual(['usage', 'output_path', 'tokens'])
    expect(problemOf(draft => { draft.usage.kind = 'units' })).toEqual(['usage', 'response_path', 'units'])
    expect(problemOf(draft => { Object.assign(draft.usage, { kind: 'units', response_path: 'a', divide: '-1' }) })).toEqual(['usage', 'divide', 'quantity'])
  })

  it('accepts a query that sends the task ID in its body', () => {
    const draft = toApiDraft(apiExamples.seedance.api)
    Object.assign(draft.query, { method: 'POST', path: 'https://api.example.com/v1/query', body: '{"task": "{task_id}"}' })
    expect(fromApiDraft(draft).query).toEqual({ method: 'POST', path: '/v1/query', body: { task: '{task_id}' } })
    draft.query.body = '[1]'
    expect(() => fromApiDraft(draft, false)).toThrow('body')
  })

  it('helps with addresses and lists', () => {
    expect(pathOnly('https://ark.example.com/api/v3/tasks?x=1')).toBe('/api/v3/tasks?x=1')
    expect(pathOnly('https://ark.example.com')).toBe('/')
    expect(suggestId('Kling 视频 2.0', [])).toBe('kling-2-0')
    expect(suggestId('视频', ['api-1'])).toBe('api-2')
    expect(suggestId('kling', ['kling'])).toBe('kling-2')
    expect(addToList('done', 'DONE')).toBe('done')
    expect(addToList('done', 'ok')).toBe('done, ok')
    expect(removeFromList('done, ok', 'OK')).toBe('done')
  })
})

describe('rewrite drafts', () => {
  it('keeps rules as they are', () => {
    const rules = Object.entries(rewriteExamples).map(([name, rule]) => ({ name, ...rule }))
    expect(buildRules(rules.map(rule => draftRule(rule as Parameters<typeof draftRule>[0])))).toEqual(rules)
    const full = {
      name: 'All', disabled: true, models: ['gpt-5*'], hosts: ['api.example.com'], accounts: [3], groups: [1, 2],
      changes: [{ target: 'param' as const, action: 'set' as const, key: 'extra', value: { list: [1, true] } }]
    }
    expect(buildRules([draftRule(full)])).toEqual([full])
  })

  it('knows the kind of a value', () => {
    expect(['5', '-0.5', 'true', '{"a":1}', '[1]', 'high', '05', '{oops', ''].map(guessKind)).toEqual(
      ['number', 'number', 'boolean', 'json', 'json', 'text', 'text', 'text', 'text'])
  })

  it('names the rule and what is wrong', () => {
    const problem = (change: object, name = 'Rule') => {
      const rule = draftRule({ name })
      Object.assign(rule.changes[0], change)
      try {
        buildRules([draftRule({ name: 'fine', changes: [{ target: 'param', action: 'remove', key: 'x' }] }), rule])
      } catch (error) {
        return error instanceof RewriteProblem ? [error.rule, error.code] : error
      }
    }
    expect(problem({ key: 'a', text: '1' }, '')).toEqual([1, 'name'])
    expect(problem({})).toEqual([1, 'key'])
    expect(problem({ key: 'Model', text: 'x' })).toEqual([1, 'fixed'])
    expect(problem({ key: 'a' })).toEqual([1, 'value'])
    expect(problem({ key: 'a', text: 'x', kind: 'number' })).toEqual([1, 'number'])
    expect(problem({ key: 'a', text: '1', kind: 'boolean' })).toEqual([1, 'boolean'])
    expect(problem({ key: 'a', text: '{', kind: 'json' })).toEqual([1, 'json'])
    expect(problem({ key: 'a', action: 'rename' })).toEqual([1, 'to'])
  })

  it('compares the request with the result', () => {
    const lines = changedLines('{\n  "a": 1,\n  "b": 2\n}', '{\n  "a": 1,\n  "service_tier": "priority"\n}')
    expect(lines).toEqual([
      { text: '{' }, { text: '  "a": 1,' }, { text: '  "b": 2', change: 'removed' }, { text: '  "service_tier": "priority"', change: 'added' }, { text: '}' }
    ])
    expect(changedLines('a\nb', 'a,\nb').some(line => line.change)).toBe(false)
  })
})
