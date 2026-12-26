export function validPercent(value: number | ''): value is number {
  return value !== '' && value >= 0 && value <= 99999999.9999 && Number(value.toFixed(4)) === value
}

export function validDomain(value: string) {
  if (!value || /[\s:/?#@*\\[\]%]/.test(value)) return false
  try {
    const host = new URL(`https://${value}`).hostname.replace(/\.$/, '')
    const labels = host.split('.')
    const suffix = labels[labels.length - 1]
    return host.length <= 253 && labels.length > 1 && suffix.length >= 2 &&
      !/^\d+$/.test(suffix) && !['localhost', 'local', 'internal', 'invalid', 'arpa'].includes(suffix) &&
      labels.every(label => /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(label))
  } catch {
    return false
  }
}

export function validBrandUrl(value: string) {
  if (!value) return true
  if (!/^https:\/\//i.test(value) || /[\s\\]|\.svgz?\b|image\/svg/i.test(value) || new TextEncoder().encode(value).length > 512) return false
  try {
    const url = new URL(value)
    return !url.username && !url.password && validDomain(url.hostname)
  } catch {
    return false
  }
}
