<template>
  <div class="space-y-3" data-testid="gemini-upstream-protocol">
    <div class="flex items-center gap-2">
      <label class="input-label mb-0" for="gemini-upstream-protocol-select">{{ t('admin.accounts.gemini.upstreamProtocol.title') }}</label>
      <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.geminiUpstreamProtocols" :user-id="userId" />
    </div>
    <select id="gemini-upstream-protocol-select" class="input" :value="modelValue" @change="changeProtocol">
      <option value="gemini">Gemini GenerateContent</option>
      <option value="chat_completions">OpenAI Chat Completions</option>
      <option value="responses">OpenAI Responses</option>
      <option value="anthropic">Anthropic Messages</option>
      <option value="adaptive">{{ t('admin.accounts.cnProviders.apiProtocol.adaptive') }}</option>
    </select>
    <p class="input-hint">{{ t('admin.accounts.gemini.upstreamProtocol.hint') }}</p>
    <div v-if="modelValue === 'adaptive'" class="space-y-3">
      <p class="input-hint">{{ t('admin.accounts.gemini.upstreamProtocol.adaptiveHint') }}</p>
      <label v-for="protocol in GEMINI_UPSTREAM_PROTOCOLS" :key="protocol" class="block">
        <span class="input-label">{{ labels[protocol] }}</span>
        <input type="url" class="input" :value="urls[protocol]" placeholder="https://api.example.com" @input="changeURL(protocol, $event)" />
      </label>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { GEMINI_UPSTREAM_PROTOCOLS, type GeminiUpstreamProtocol, type GeminiProtocolURLs } from '@/utils/geminiUpstreamProtocol'
const props = defineProps<{ modelValue: GeminiUpstreamProtocol; urls: GeminiProtocolURLs; userId?: number }>()
const emit = defineEmits<{ 'update:modelValue': [value: GeminiUpstreamProtocol]; 'update:urls': [value: GeminiProtocolURLs] }>()
const { t } = useI18n()
const labels = { gemini: 'Gemini GenerateContent', chat_completions: 'OpenAI Chat Completions', responses: 'OpenAI Responses', anthropic: 'Anthropic Messages' }
function changeProtocol(event: Event) { emit('update:modelValue', (event.target as HTMLSelectElement).value as GeminiUpstreamProtocol) }
function changeURL(protocol: keyof GeminiProtocolURLs, event: Event) {
  emit('update:urls', { ...props.urls, [protocol]: (event.target as HTMLInputElement).value })
}
</script>
