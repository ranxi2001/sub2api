import type { UserErrorRequestDetail } from '@/types'

/** A bounded allowlist: never copy upstream error bodies, messages, credentials, IPs or headers. */
export function usageSupportSummary(detail: UserErrorRequestDetail): string {
  const singleLine = (value: string | undefined) => (value || '-').replace(/[\r\n\t]/g, ' ').slice(0, 256)
  return [
    `Error record: ${detail.id}`,
    `Gateway request ID: ${singleLine(detail.request_id)}`,
    `Time: ${singleLine(detail.created_at)}`,
    `Model: ${singleLine(detail.model)}`,
    `Group: ${singleLine(detail.group_name)}`,
    `HTTP: ${detail.status_code}`,
    `Category: ${singleLine(detail.category)}`,
    `Upstream HTTP: ${detail.upstream_status_code ?? '-'}`,
  ].join('\n')
}

/** Explain the observation without replacing the backend category or asserting an unproven cause. */
export function usageErrorGuidance(detail: UserErrorRequestDetail): string {
  if (detail.status_code === 499) return 'usage.troubleshooting.disconnected'
  if (detail.category === 'transport_error') return 'usage.troubleshooting.transport'
  if (detail.category === 'quota') return 'usage.troubleshooting.quota'
  if (detail.category === 'auth') return 'usage.troubleshooting.auth'
  if (detail.category === 'invalid_request') return 'usage.troubleshooting.invalid'
  if (detail.status_code === 429 || detail.category === 'rate_limit') return 'usage.troubleshooting.rateLimit'
  return 'usage.troubleshooting.unknown'
}
