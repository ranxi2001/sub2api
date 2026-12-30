import { computed, reactive, ref } from 'vue'
import type { PriceEdit, PriceProfile, PriceRow } from '@/api/admin/priceCatalog'
import { abilities, modalities } from '@/components/modelPlaza/plazaFacts'

export function useCatalogProfileDraft(row: PriceRow | null, p: (key: string) => string) {
  const initialProfile = row?.profile
  const profileEnabled = ref(!!initialProfile)
  const profile = reactive({
    display_name: initialProfile?.display_name ?? '',
    provider: initialProfile?.provider ?? '',
    icon: initialProfile?.icon ?? '',
    description: initialProfile?.description ?? '',
    status: initialProfile?.status ?? 'active',
  })
  const profileTags = ref(initialProfile?.tags?.join(', ') ?? '')
  const profileEndpoints = ref(initialProfile?.endpoints?.join(', ') ?? '')
  // Specifications start from the automatic values. Only a changed one is stored.
  const automatic = computed(() => row?.facts ?? {})
  const limitKeys = ['context_tokens', 'max_output_tokens'] as const
  const limitLabels = { context_tokens: 'contextTokens', max_output_tokens: 'maxOutputTokens' } as const
  const limits = reactive<Record<typeof limitKeys[number], number | string>>({
    context_tokens: initialProfile?.context_tokens ?? '', max_output_tokens: initialProfile?.max_output_tokens ?? '',
  })
  const factLists = [
    { key: 'input', label: 'inputTypes', texts: 'modalities', values: modalities },
    { key: 'output', label: 'outputTypes', texts: 'modalities', values: modalities },
    { key: 'capabilities', label: 'capabilities', texts: 'abilities', values: abilities },
  ] as const
  type FactList = typeof factLists[number]['key']
  const choices = reactive<Record<FactList, string[]>>({
    input: [...initialProfile?.input ?? []], output: [...initialProfile?.output ?? []], capabilities: [...initialProfile?.capabilities ?? []],
  })
  const chosen = (key: FactList) => choices[key].length ? choices[key] : automatic.value[key] ?? []
  function toggleFact(key: FactList, value: string) {
    const current = chosen(key)
    choices[key] = current.includes(value) ? current.filter(item => item !== value) : [...current, value]
  }
  const split = (s: string) => s.split(/[,，]/).map(item => item.trim()).filter(Boolean)

  function profileFields(): Pick<PriceEdit, 'profile' | 'clear_profile'> {
    if (!profileEnabled.value) return initialProfile ? { clear_profile: true } : {}
    const icon = profile.icon.trim()
    if (icon && !/^[A-Za-z][A-Za-z0-9_-]{0,39}$/.test(icon)) throw new Error(p('invalidIcon'))
    const display: PriceProfile = { status: profile.status }
    if (profile.display_name.trim()) display.display_name = profile.display_name.trim()
    if (profile.provider.trim()) display.provider = profile.provider.trim()
    if (profile.description.trim()) display.description = profile.description.trim()
    if (icon) display.icon = icon
    if (profileTags.value.trim()) display.tags = split(profileTags.value)
    if (profileEndpoints.value.trim()) display.endpoints = split(profileEndpoints.value)
    for (const key of limitKeys) {
      const raw = String(limits[key] ?? '').trim()
      if (!raw) continue
      const value = Number(raw)
      if (!Number.isSafeInteger(value) || value < 1 || value > 1e9) throw new Error(p('invalidLimit'))
      display[key] = value
    }
    for (const { key } of factLists) if (choices[key].length) display[key] = [...choices[key]]
    return { profile: display }
  }

  return {
    initialProfile, profileEnabled, profile, profileTags, profileEndpoints,
    automatic, limitKeys, limitLabels, limits, factLists, choices, chosen, toggleFact, profileFields,
  }
}

export type CatalogProfileDraft = ReturnType<typeof useCatalogProfileDraft>
