<template>
  <div class="space-y-5 p-6">
    <p v-if="loading" class="text-sm text-gray-500">{{ t('common.loading') }}</p>
    <template v-if="form">
      <div class="flex items-center justify-between gap-4">
        <div>
          <label for="request-failover-enabled" class="font-medium text-gray-900 dark:text-white">{{ t(`${text}.enabled`) }}</label>
          <p class="text-sm text-gray-500 dark:text-gray-400">{{ t(`${text}.enabledHint`) }}</p>
        </div>
        <Toggle id="request-failover-enabled" v-model="form.enabled" data-testid="request-failover-enabled" />
      </div>
      <div v-if="form.enabled" class="space-y-4 border-t border-gray-100 pt-4 dark:border-dark-700">
        <div>
          <h3 class="font-medium text-gray-900 dark:text-white">{{ t(`${text}.timeoutTitle`) }}</h3>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t(`${text}.timeoutHint`) }}</p>
        </div>
        <div class="grid gap-4 sm:grid-cols-3">
          <div v-for="field in fields" :key="field.key">
            <label :for="`request-failover-${field.key}`" class="mb-2 block text-sm font-medium text-gray-700 dark:text-gray-300">
              {{ t(`${text}.${field.label}`) }}
            </label>
            <input
              :id="`request-failover-${field.key}`"
              v-model.number="form[field.key]"
              type="number"
              step="1"
              :min="field.min"
              :max="field.max"
              class="input w-full"
              :disabled="saving"
            />
            <p class="mt-1.5 text-xs text-gray-500 dark:text-gray-400">{{ t(`${text}.${field.label}Hint`) }}</p>
          </div>
        </div>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ t(`${text}.costHint`) }}</p>
      </div>
      <div class="flex items-center justify-end gap-3 border-t border-gray-100 pt-4 dark:border-dark-700">
        <p v-if="error" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>
        <p v-if="notice" role="status" class="text-sm text-green-600 dark:text-green-400">{{ notice }}</p>
        <button type="button" class="btn btn-primary btn-sm shrink-0" data-testid="request-failover-save" :disabled="saving || loading" @click="save">
          {{ saving ? t('common.saving') : t('common.save') }}
        </button>
      </div>
    </template>
    <div v-else-if="!loading" class="flex items-center gap-3">
      <p role="alert" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>
      <button type="button" class="btn btn-secondary btn-sm" @click="load">{{ t('common.refresh') }}</button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api'
import type { RequestFailoverSettings } from '@/api/admin/settings'
import Toggle from '@/components/common/Toggle.vue'
import { extractApiErrorMessage } from '@/utils/apiError'

const text = 'admin.settings.requestFailover'
const fields = [
  { key: 'first_output_seconds', label: 'normalSeconds', min: 5, max: 1800 },
  { key: 'high_effort_first_output_seconds', label: 'highEffortSeconds', min: 5, max: 1800 },
  { key: 'max_timeout_switches', label: 'maxSwitches', min: 0, max: 5 },
] as const

const { t } = useI18n()
const form = ref<RequestFailoverSettings | null>(null)
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const notice = ref('')

async function load() {
  loading.value = true
  error.value = ''
  try {
    form.value = { ...(await adminAPI.settings.getRequestFailoverSettings()) }
  } catch {
    error.value = t(`${text}.loadFailed`)
  } finally {
    loading.value = false
  }
}

function invalidReason(settings: RequestFailoverSettings): string {
  for (const { key, label, min, max } of fields) {
    // An emptied number input holds an empty string.
    if (!Number.isInteger(settings[key]) || settings[key] < min || settings[key] > max) {
      return t(`${text}.outOfRange`, { name: t(`${text}.${label}`), min, max })
    }
  }
  return settings.high_effort_first_output_seconds < settings.first_output_seconds ? t(`${text}.highEffortTooShort`) : ''
}

async function save() {
  if (!form.value || saving.value) return
  notice.value = ''
  error.value = invalidReason(form.value)
  if (error.value) return
  saving.value = true
  try {
    form.value = { ...(await adminAPI.settings.updateRequestFailoverSettings({ ...form.value })) }
    notice.value = t(`${text}.saved`)
  } catch (err: unknown) {
    error.value = extractApiErrorMessage(err, t(`${text}.saveFailed`))
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>
