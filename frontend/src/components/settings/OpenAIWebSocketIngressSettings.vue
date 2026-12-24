<template>
  <div class="space-y-5 p-6" data-testid="openai-ws-ingress-settings">
    <div v-if="loading" class="flex items-center gap-2 text-gray-500" data-testid="openai-ws-ingress-loading">
      <div class="h-4 w-4 animate-spin rounded-full border-b-2 border-primary-600"></div>
      {{ t('common.loading') }}
    </div>

    <div v-else-if="loadFailed" class="space-y-3" role="alert">
      <p class="text-sm text-red-600 dark:text-red-400">{{ t('admin.settings.openaiWebSocketIngress.loadFailed') }}</p>
      <button type="button" class="btn btn-secondary btn-sm" data-testid="openai-ws-ingress-retry" @click="loadSettings">
        {{ t('common.refresh') }}
      </button>
    </div>

    <template v-else>
      <div class="grid gap-3 lg:grid-cols-3">
        <label
          v-for="option in options"
          :key="option.mode"
          :data-testid="`openai-ws-ingress-mode-${option.mode}`"
          class="cursor-pointer rounded-lg border p-4 transition-colors"
          :class="selectedMode === option.mode
            ? 'border-primary-500 bg-primary-50 ring-1 ring-primary-500 dark:border-primary-400 dark:bg-primary-900/20'
            : 'border-gray-200 hover:border-primary-300 dark:border-dark-700 dark:hover:border-primary-500'"
        >
          <input v-model="selectedMode" class="sr-only" type="radio" name="openai-ws-ingress-mode" :value="option.mode" />
          <span class="block font-medium text-gray-900 dark:text-white">{{ t(option.title) }}</span>
          <span class="mt-1 block text-sm text-gray-500 dark:text-gray-400">{{ t(option.description) }}</span>
        </label>
      </div>

      <p v-if="mismatch" class="text-sm text-amber-600 dark:text-amber-400" role="status">
        {{ t('admin.settings.openaiWebSocketIngress.mismatch') }}
      </p>
      <p v-else-if="saved" class="text-sm text-green-600 dark:text-green-400" role="status">
        {{ t('admin.settings.openaiWebSocketIngress.saved') }}
      </p>
      <p v-if="saveError" class="text-sm text-red-600 dark:text-red-400" role="alert">
        {{ t('admin.settings.openaiWebSocketIngress.saveFailed') }}
      </p>

      <div class="flex justify-end border-t border-gray-100 pt-4 dark:border-dark-700">
        <button
          type="button"
          class="btn btn-primary btn-sm"
          data-testid="openai-ws-ingress-save"
          :disabled="saving || !dirty"
          @click="saveSettings"
        >
          <svg v-if="saving" class="mr-1 h-4 w-4 animate-spin" fill="none" viewBox="0 0 24 24">
            <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
            <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 0 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
          </svg>
          {{ saving ? t('common.saving') : t('common.save') }}
        </button>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api'
import type { OpenAIWebSocketIngressMode } from '@/api/admin/settings'

const { t } = useI18n()
const loading = ref(true)
const loadFailed = ref(false)
const saving = ref(false)
const saveError = ref(false)
const saved = ref(false)
const mismatch = ref(false)
const selectedMode = ref<OpenAIWebSocketIngressMode>('auto')
const loadedMode = ref<OpenAIWebSocketIngressMode>('auto')

const options = [
  { mode: 'auto' as const, title: 'admin.settings.openaiWebSocketIngress.modes.auto.title', description: 'admin.settings.openaiWebSocketIngress.modes.auto.description' },
  { mode: 'enabled' as const, title: 'admin.settings.openaiWebSocketIngress.modes.enabled.title', description: 'admin.settings.openaiWebSocketIngress.modes.enabled.description' },
  { mode: 'disabled' as const, title: 'admin.settings.openaiWebSocketIngress.modes.disabled.title', description: 'admin.settings.openaiWebSocketIngress.modes.disabled.description' },
]

const dirty = computed(() => selectedMode.value !== loadedMode.value)

function normalizeMode(value: unknown, enabled: unknown): OpenAIWebSocketIngressMode {
  if (value === 'auto' || value === 'enabled' || value === 'disabled') return value
  return enabled === false ? 'disabled' : 'auto'
}

async function loadSettings() {
  loading.value = true
  loadFailed.value = false
  saveError.value = false
  mismatch.value = false
  try {
    const response = await adminAPI.settings.getOpenAIWebSocketIngressSettings() as unknown as { mode?: unknown; enabled?: unknown }
    const mode = normalizeMode(response.mode, response.enabled)
    selectedMode.value = mode
    loadedMode.value = mode
  } catch {
    loadFailed.value = true
  } finally {
    loading.value = false
  }
}

async function saveSettings() {
  if (!dirty.value || saving.value) return
  saving.value = true
  saveError.value = false
  saved.value = false
  mismatch.value = false
  try {
    const submittedMode = selectedMode.value
    const response = await adminAPI.settings.updateOpenAIWebSocketIngressSettings({ mode: selectedMode.value }) as unknown as { mode?: unknown; enabled?: unknown }
    const mode = normalizeMode(response.mode, response.enabled)
    selectedMode.value = mode
    loadedMode.value = mode
    mismatch.value = mode !== submittedMode
    saved.value = !mismatch.value
  } catch {
    saveError.value = true
  } finally {
    saving.value = false
  }
}

onMounted(loadSettings)
</script>
