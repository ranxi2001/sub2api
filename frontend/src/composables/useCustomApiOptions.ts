import { onBeforeMount, ref, watch, type Ref } from 'vue'
import { customUpstreamAPI } from '@/api/admin/customUpstream'
import type { OpenAIEndpointCapability } from '@/types'

/** The custom interfaces as choices of an account form. Loads once the form needs them. */
export function useCustomApiOptions(needed: Ref<boolean>) {
  const options = ref<{ value: OpenAIEndpointCapability; label: string }[]>([])
  const load = async (yes: boolean) => {
    if (!yes) return
    try {
      const { items } = await customUpstreamAPI.apis()
      options.value = items.map(({ id, name }) => ({ value: `custom:${id}` as const, label: name }))
    } catch {
      // The form works without them, and keeps what is already chosen.
    }
  }
  // The form may declare what "needed" reads further down.
  onBeforeMount(() => watch(needed, load, { immediate: true }))

  /** Also lists a chosen interface that could not be loaded or was deleted. */
  const withChosen = (chosen: OpenAIEndpointCapability[]) => [
    ...options.value,
    ...chosen.filter(value => value.startsWith('custom:') && !options.value.some(option => option.value === value))
      .map(value => ({ value, label: value.slice('custom:'.length) }))
  ]
  return { withChosen }
}
