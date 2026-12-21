import type { UpstreamChannel } from '@/api/admin/upstreamChannels'

export function validRechargeURL(value: string): boolean {
  const raw = value.trim()
  if (!raw) return true
  if (raw.length > 2048 || /[\s\\?#]/.test(raw)) return false
  try {
    const url = new URL(raw)
    return ['http:', 'https:'].includes(url.protocol) && !!url.hostname && !url.username && !url.password
  } catch { return false }
}
export function channelRechargeLink(channel: UpstreamChannel): string {
  for (const value of [channel.recharge_url, channel.platform_url]) {
    if (value?.trim() && validRechargeURL(value)) return value.trim()
  }
  return ''
}
