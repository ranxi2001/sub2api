<template>
  <div class="space-y-3">
    <p class="text-xs text-gray-500 dark:text-dark-300">{{ e('usageProfilesHint') }}</p>
    <p v-if="!profiles" role="alert" class="text-xs text-red-600">{{ e('profilesInvalid') }}</p>
    <div v-for="(profile, index) in profiles || []" :key="index" class="space-y-3 rounded-lg border border-gray-200 p-3 dark:border-dark-600" :data-testid="'usage-profile-' + index">
      <div class="flex items-end gap-2">
        <label class="min-w-0 flex-1">{{ e('profileModels') }}
          <input :value="profile.models.join(', ')" class="input mt-1 w-full font-mono text-xs" :data-testid="'profile-models-' + index" placeholder="model-a, model-b" @change="setModels(index, $event)" />
        </label>
        <button type="button" class="text-xs text-red-600" :data-testid="'profile-remove-' + index" @click="remove(index)">{{ t('common.delete') }}</button>
      </div>
      <label class="block">{{ e('usage') }}
        <select :value="profile.usage.kind" class="input mt-1 w-full" :data-testid="'profile-kind-' + index" @change="setField(index, 'kind', $event)">
          <option v-for="kind in ['request', 'units', 'tokens']" :key="kind" :value="kind">{{ e('usageKinds.' + kind) }}</option>
        </select>
      </label>
      <template v-if="profile.usage.kind === 'units'">
        <div class="grid gap-3 sm:grid-cols-2">
          <label>{{ e('unit') }}<select :value="profile.usage.unit || ''" class="input mt-1 w-full" @change="setField(index, 'unit', $event)"><option value="">{{ e('optional') }}</option><option v-for="unit in units" :key="unit" :value="unit">{{ t('customUpstream.units.' + unit) }}</option></select></label>
          <label>{{ e('defaultQuantity') }}<input :value="profile.usage.default ?? ''" type="number" min="0" step="any" class="input mt-1 w-full" @change="setField(index, 'default', $event, true)" /></label>
        </div>
        <div v-for="side in sides" :key="side.path" class="grid grid-cols-[minmax(0,1fr)_6rem] gap-3">
          <label>{{ e('fields.' + side.path) }}<input :value="profile.usage[side.path] || ''" class="input mt-1 w-full font-mono text-xs" :data-testid="'profile-' + side.path + '-' + index" @change="setField(index, side.path, $event)" /></label>
          <label>{{ e('divide') }}<input :value="profile.usage[side.divide] ?? ''" type="number" min="0" step="any" placeholder="1" class="input mt-1 w-full" :data-testid="'profile-' + side.divide + '-' + index" @change="setField(index, side.divide, $event, true)" /></label>
        </div>
        <p class="text-xs text-gray-500">{{ e('divideHint') }}</p>
      </template>
      <div v-if="profile.usage.kind === 'tokens'" class="grid gap-3 sm:grid-cols-2">
        <label v-for="field in tokenFields" :key="field">{{ e('fields.' + field) }}<input :value="profile.usage[field] || ''" class="input mt-1 w-full font-mono text-xs" :data-testid="'profile-' + field + '-' + index" @change="setField(index, field, $event)" /></label>
      </div>
    </div>
    <button type="button" class="text-xs font-medium text-primary-700" :disabled="!profiles" data-testid="profile-add" @click="add">+ {{ e('profileAdd') }}</button>
    <details>
      <summary class="cursor-pointer text-xs text-gray-500">{{ e('profileAdvanced') }}</summary>
      <textarea :value="modelValue" rows="6" class="input mt-2 w-full font-mono text-xs" :placeholder="example" data-testid="usage-profiles" @input="emit('update:modelValue', ($event.target as HTMLTextAreaElement).value)" />
    </details>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { CustomApiUsage } from '@/api/admin/customUpstream'
import { splitList, units } from './customApiDraft'

const props = defineProps<{ modelValue: string }>()
const emit = defineEmits<{ 'update:modelValue': [value: string] }>()
const { t } = useI18n()
const e = (key: string) => t('customUpstream.editor.' + key)
type Profile = { models: string[]; usage: CustomApiUsage }
const profiles = computed<Profile[] | null>(() => {
  if (!props.modelValue.trim()) return []
  try {
    const parsed: unknown = JSON.parse(props.modelValue)
    if (!Array.isArray(parsed) || !parsed.every(p => p && typeof p === 'object' && Array.isArray(p.models) && p.models.every((m: unknown) => typeof m === 'string') && p.usage && typeof p.usage === 'object' && !Array.isArray(p.usage))) return null
    return parsed as Profile[]
  } catch { return null }
})
const example = '[{"models":["video-model"],"usage":{"kind":"units","response_path":"duration_ms","divide":1000,"unit":"second"}}]'
const sides = [{ path: 'response_path', divide: 'divide' }, { path: 'request_path', divide: 'request_divide' }] as const
const tokenFields = ['input_path', 'cached_path', 'output_path'] as const
function update(change: (list: Profile[]) => void) {
  if (!profiles.value) return
  const list = structuredClone(profiles.value)
  change(list)
  emit('update:modelValue', JSON.stringify(list, null, 2))
}
function add() { update(list => list.push({ models: [], usage: { kind: 'request' } })) }
function remove(index: number) { update(list => list.splice(index, 1)) }
function setModels(index: number, event: Event) { update(list => { list[index].models = splitList((event.target as HTMLInputElement).value) }) }
function setField(index: number, field: keyof CustomApiUsage, event: Event, numeric = false) {
  const raw = (event.target as HTMLInputElement).value
  update(list => {
    const usage = list[index].usage as unknown as Record<string, unknown>
    if (raw === '') delete usage[field]
    else usage[field] = numeric ? Number(raw) : raw
  })
}
</script>
