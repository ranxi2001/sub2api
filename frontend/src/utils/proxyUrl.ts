import type { Proxy } from '@/types'

type ProxyEndpoint = Pick<Proxy, 'protocol' | 'host' | 'port'>

export function formatProxyAddress(proxy: ProxyEndpoint): string {
  return proxy.protocol === 'ipv6' ? `ipv6://[${proxy.host}]` : `${proxy.host}:${proxy.port}`
}

export function formatProxyUrl(proxy: ProxyEndpoint, auth = ''): string {
  const address = formatProxyAddress(proxy)
  return proxy.protocol === 'ipv6' ? address : `${proxy.protocol}://${auth}${address}`
}
