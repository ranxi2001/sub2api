import { describe, expect, it } from 'vitest'
import { providerErrorText } from '../providerErrors'

const text = (error: unknown) => providerErrorText(error, (key, values) => `${key.replace('matureProviders.errors.', '')} ${JSON.stringify(values ?? {})}`)

describe('provider error text', () => {
  it.each([
    [{ status: 409, reason: 'PROVIDER_REVISION' }, 'conflict'],
    [{ status: 502, reason: 'PROVIDER_LOGIN_FAILED' }, 'loginRejected'],
    [{ reason: 'PROVIDER_ACCOUNT_ELSEWHERE', account_id: 3 }, 'keyElsewhere'],
    [{ status: 404, reason: 'ACCOUNT_NOT_FOUND' }, 'accountGone'],
    [{ message: 'Network Error' }, 'network'],
    [{ status: 500, message: 'Request failed with status code 500' }, 'server'],
    [{ status: 422, message: 'nope' }, 'other']
  ])('%j reads as %s', (error, key) => {
    expect(text(error).split(' ')[0]).toBe(key)
  })
  it('names the account that already has the key', () => {
    expect(text({ reason: 'PROVIDER_ACCOUNT_ELSEWHERE', account_id: 3 })).toContain('"id":3')
  })
  it('does not show the raw client message for a server failure', () => {
    expect(text({ status: 500, message: 'Request failed with status code 500' })).not.toContain('Request failed')
  })
})
