import { describe, expect, it } from 'vitest'
import {
  formatErrorMessageForStatus,
  formatErrorStatusLabel,
  isClientDisconnectedStatus,
} from '../errorBadges'

const t = (key: string) => key

describe('errorBadges 499 formatting', () => {
  it('identifies HTTP 499 as client-disconnected status', () => {
    expect(isClientDisconnectedStatus(499)).toBe(true)
    expect(isClientDisconnectedStatus(502)).toBe(false)
    expect(isClientDisconnectedStatus(null)).toBe(false)
    expect(isClientDisconnectedStatus(undefined)).toBe(false)
  })

  it('formats 499 status badge label while keeping other status codes numeric', () => {
    expect(formatErrorStatusLabel(499, t)).toBe('usage.errors.status499Badge')
    expect(formatErrorStatusLabel(502, t)).toBe('502')
    expect(formatErrorStatusLabel(0, t)).toBe('-')
    expect(formatErrorStatusLabel(null, t)).toBe('-')
  })

  it('replaces empty or generic cancel messages on 499 while preserving specific messages', () => {
    expect(formatErrorMessageForStatus(499, '', t)).toBe('usage.errors.status499Label')
    expect(formatErrorMessageForStatus(499, '   ', t)).toBe('usage.errors.status499Label')
    expect(formatErrorMessageForStatus(499, 'context canceled', t)).toBe('usage.errors.status499Label')
    expect(formatErrorMessageForStatus(499, 'Post "https://example.invalid": context canceled', t)).toBe(
      'Post "https://example.invalid": context canceled'
    )
    expect(formatErrorMessageForStatus(499, 'Client closed request', t)).toBe('usage.errors.status499Label')
    expect(formatErrorMessageForStatus(499, 'custom gateway policy note', t)).toBe('custom gateway policy note')
    expect(formatErrorMessageForStatus(502, '', t)).toBe('')
    expect(formatErrorMessageForStatus(502, 'context canceled', t)).toBe('context canceled')
  })

})
