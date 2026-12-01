export const MAX_ACCOUNT_OPS_RECIPIENTS = 10

export function accountOpsRecipients(raw: string): string[] {
  const seen = new Set<string>()
  return raw.split(/[,;\n]+/).map(value => value.trim()).filter(value => {
    const identity = value.toLowerCase()
    if (!value || seen.has(identity)) return false
    seen.add(identity)
    return true
  })
}
