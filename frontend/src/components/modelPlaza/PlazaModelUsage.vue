<template>
  <div class="space-y-5 text-sm text-gray-700 dark:text-dark-200">
    <div v-if="!callable.length" data-usage-unavailable class="rounded-xl border border-amber-200 bg-amber-50 p-4 text-amber-900 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-100">
      <p class="font-medium">{{ t('modelPlaza.usage.none') }}</p>
      <p class="mt-1 text-sm">{{ t('modelPlaza.usage.noneHint') }}</p>
      <RouterLink :to="keysRoute" class="btn btn-primary btn-sm mt-3">
        <Icon name="key" size="sm" />{{ t(authStore.isAuthenticated ? 'modelPlaza.usage.openKeys' : 'modelPlaza.usage.signIn') }}
      </RouterLink>
    </div>
    <template v-else>
      <label class="block">
        <span class="font-medium text-gray-900 dark:text-white">{{ t('modelPlaza.usage.group') }}</span>
        <select v-model="groupId" data-usage-group class="input mt-1.5">
          <option v-for="{ group: option } in callable" :key="option.id" :value="option.id">
            {{ option.name }} · {{ option.user_rate_multiplier ?? option.rate_multiplier }}×
          </option>
        </select>
        <span class="mt-1.5 block text-xs text-gray-500 dark:text-dark-300">{{ t('modelPlaza.usage.groupHint') }}</span>
      </label>

      <div v-if="offer.group.client" class="rounded-xl border border-amber-200 bg-amber-50 p-4 text-amber-900 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-100" data-usage-client>
        <p class="font-medium">{{ t('modelPlaza.usage.clientOnly', { client: t('modelPlaza.usage.clients.' + offer.group.client) }) }}</p>
        <p class="mt-1">{{ t('modelPlaza.usage.clientHint') }}</p>
      </div>
      <template v-else>
        <div>
          <p id="plaza-usage-api" class="font-medium text-gray-900 dark:text-white">{{ t('modelPlaza.usage.api') }}</p>
          <div class="mt-1.5 flex flex-wrap gap-2" role="group" aria-labelledby="plaza-usage-api">
            <button v-for="option in apis" :key="option" type="button" class="choice" data-usage-api :aria-pressed="api === option" @click="chosenApi = option">
              {{ t('modelPlaza.usage.apis.' + option) }}
            </button>
          </div>
        </div>

        <div class="flex items-center gap-2 rounded-xl bg-gray-100 py-1 pl-3 pr-1 dark:bg-dark-900">
          <span class="shrink-0 text-xs font-semibold text-gray-500 dark:text-dark-300">POST</span>
          <code class="min-w-0 flex-1 break-all py-1.5 text-xs text-gray-900 dark:text-white" data-usage-url>{{ url }}</code>
          <button type="button" class="copy" :aria-label="t('modelPlaza.usage.copyUrl')" @click="copyToClipboard(url)"><Icon name="copy" size="sm" /></button>
        </div>

        <div class="overflow-hidden rounded-xl border border-gray-200 dark:border-dark-700">
          <div class="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-gray-200 bg-gray-50 px-3 py-2 dark:border-dark-700 dark:bg-dark-900/60">
            <div class="flex gap-1" role="group" :aria-label="t('modelPlaza.usage.language')">
              <button v-for="option in sampleLanguages" :key="option" type="button" class="language" data-usage-language :aria-pressed="language === option" @click="language = option">
                {{ languageNames[option] }}
              </button>
            </div>
            <label v-if="canStream(api)" class="ml-auto inline-flex items-center gap-2 text-xs">
              <input v-model="streaming" type="checkbox" data-usage-stream class="rounded border-gray-300 text-primary-600 focus:ring-primary-500 disabled:opacity-60 dark:border-dark-500 dark:bg-dark-800" :disabled="offer.group.stream_only" />
              {{ t(offer.group.stream_only ? 'modelPlaza.usage.streamOnly' : 'modelPlaza.usage.stream') }}
            </label>
            <button type="button" class="btn btn-secondary btn-sm" :class="{ 'ml-auto': !canStream(api) }" data-usage-copy @click="copyToClipboard(code)">
              <Icon name="copy" size="sm" />{{ t('common.copy') }}
            </button>
          </div>
          <pre tabindex="0" class="overflow-x-auto bg-white p-4 text-xs leading-relaxed text-gray-900 dark:bg-dark-900 dark:text-gray-100"><code data-usage-code>{{ code }}</code></pre>
        </div>
        <p v-if="install" class="text-xs text-gray-500 dark:text-dark-300">
          {{ t('modelPlaza.usage.install') }} <code class="rounded bg-gray-100 px-1.5 py-0.5 text-gray-900 dark:bg-dark-700 dark:text-white">{{ install }}</code>
        </p>
        <p v-if="api === 'videos' || api === 'seedance'">{{ t('modelPlaza.usage.async') }}</p>
      </template>

      <div class="flex flex-wrap items-center justify-between gap-3 rounded-xl bg-primary-50 p-4 dark:bg-primary-500/10">
        <p class="min-w-0 flex-1">{{ t(offer.group.client ? 'modelPlaza.usage.keyClient' : 'modelPlaza.usage.key', { placeholder: sampleKey, group: offer.group.name }) }}</p>
        <RouterLink :to="keysRoute" class="btn btn-primary btn-sm shrink-0">
          <Icon name="key" size="sm" />{{ t(authStore.isAuthenticated ? 'modelPlaza.usage.openKeys' : 'modelPlaza.usage.signIn') }}
        </RouterLink>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { PlazaAPI } from '@/api/modelPlaza'
import { useClipboard } from '@/composables/useClipboard'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import type { PlazaOffer } from './plazaCatalog'
import { buildSample, canStream, isPlazaAPI, requestUrl, sampleKey, sampleLanguages, siteRoot, type SampleLanguage } from './plazaSamples'

const props = defineProps<{ offers: PlazaOffer[]; imageOutput?: boolean }>()
const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const { copyToClipboard } = useClipboard()
const languageNames: Record<SampleLanguage, string> = { curl: 'cURL', python: 'Python', javascript: 'JavaScript' }

// A newer backend can name an API that this page has no sample for.
const known = (offer: PlazaOffer) => (offer.model.apis ?? []).filter(isPlazaAPI)
const callable = computed(() => props.offers.filter(offer => known(offer).length))
// A group that any client can call is more useful to start with.
const start = () => callable.value.find(offer => !offer.group.client) ?? callable.value[0]
const groupId = ref(start()?.group.id)
const offer = computed(() => callable.value.find(({ group }) => group.id === groupId.value) ?? callable.value[0])
watch(callable, list => { if (!list.some(({ group }) => group.id === groupId.value)) groupId.value = start()?.group.id })

const apis = computed<PlazaAPI[]>(() => offer.value ? known(offer.value) : [])
const chosenApi = ref<PlazaAPI>()
const api = computed(() => chosenApi.value && apis.value.includes(chosenApi.value) ? chosenApi.value : apis.value[0])
const language = ref<SampleLanguage>('curl')
const wantsStream = ref(false)
const streaming = computed({
  get: () => canStream(api.value) && (offer.value.group.stream_only || wantsStream.value),
  set: value => { wantsStream.value = value }
})

const request = computed(() => ({
  api: api.value, stream: streaming.value, model: offer.value.model.name, platform: offer.value.model.platform,
  root: siteRoot(appStore.cachedPublicSettings?.api_base_url, window.location.origin),
  prompt: t(api.value === 'videos' || api.value === 'seedance' ? 'modelPlaza.usage.videoPrompt'
    : props.imageOutput || api.value === 'images' || api.value === 'image_edits' ? 'modelPlaza.usage.imagePrompt' : 'modelPlaza.usage.prompt'),
  imageOutput: props.imageOutput
}))
const url = computed(() => requestUrl(request.value))
const code = computed(() => buildSample(language.value, request.value))
const install = computed(() => {
  if (language.value === 'curl') return ''
  const python = language.value === 'python'
  switch (api.value) {
    case 'messages': return python ? 'pip install anthropic' : 'npm install @anthropic-ai/sdk'
    case 'gemini': return python ? 'pip install google-genai' : 'npm install @google/genai'
    case 'videos':
    case 'seedance':
    case 'systemone': return python ? 'pip install requests' : ''
    default: return python ? 'pip install openai' : 'npm install openai'
  }
})
const keysRoute = computed(() => authStore.isAuthenticated ? '/keys' : { path: '/login', query: { redirect: '/keys' } })
</script>

<style scoped>
.choice {
  @apply rounded-lg border border-gray-200 px-3 py-1.5 text-sm transition hover:border-primary-400 aria-pressed:border-primary-500 aria-pressed:bg-primary-50 aria-pressed:font-medium aria-pressed:text-primary-700 dark:border-dark-600 dark:hover:border-primary-500 dark:aria-pressed:bg-primary-500/15 dark:aria-pressed:text-primary-300;
}
.language {
  @apply rounded-md px-2.5 py-1 text-xs font-medium text-gray-500 transition hover:text-primary-600 aria-pressed:bg-white aria-pressed:text-gray-900 aria-pressed:shadow-sm dark:text-dark-300 dark:aria-pressed:bg-dark-700 dark:aria-pressed:text-white;
}
.copy {
  @apply shrink-0 rounded-md p-2 text-gray-500 hover:bg-white hover:text-primary-600 dark:text-dark-300 dark:hover:bg-dark-700;
}
</style>
