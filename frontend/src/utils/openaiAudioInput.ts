import type { Account } from '@/types'

// Stored as an opt-out so that accounts without the key keep accepting audio.
const AUDIO_INPUT_DISABLED_KEY = 'audio_input_disabled'

export function isAudioInputDisabled(account?: Pick<Account, 'platform' | 'extra'> | null): boolean {
  return account?.platform === 'openai' && account.extra?.[AUDIO_INPUT_DISABLED_KEY] === true
}

// Creating and editing replace extra, so the default is expressed by omitting
// the key. Bulk updates merge it and need an explicit false to clear a saved true.
export function writeAudioInput(extra: Record<string, unknown>, allowed: boolean, bulk = false) {
  if (bulk || !allowed) extra[AUDIO_INPUT_DISABLED_KEY] = !allowed
  else delete extra[AUDIO_INPUT_DISABLED_KEY]
}
