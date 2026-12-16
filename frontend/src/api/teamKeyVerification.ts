import { getStatus } from './totp'

export interface ApiKeyVerificationPayload { method: 'password'; password: string; code?: string }
export interface ApiKeyVerificationFactors { available_methods: string[]; required: boolean; totp_enabled?: boolean }
export function needsKeyVerification(f: ApiKeyVerificationFactors | null): boolean {
  return f?.required ?? true
}
export const teamKeyVerificationAPI = {
  async getVerificationFactors(): Promise<ApiKeyVerificationFactors> {
    // The team endpoints always require the password. Show the extra field on lookup failure.
    const status = await getStatus().catch(() => null)
    return { available_methods: ['password'], required: true, totp_enabled: status?.enabled }
  },
}
