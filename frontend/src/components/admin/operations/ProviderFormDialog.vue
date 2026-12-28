<template>
  <BaseDialog show :title="t(provider ? 'matureProviders.edit' : 'matureProviders.add')" width="normal" @close="close">
    <form id="provider-form" class="space-y-5" data-testid="provider-save" novalidate @submit.prevent="save">
      <p v-if="error" role="alert" class="rounded-lg bg-red-50 px-3 py-2 text-sm text-red-700 dark:bg-red-950/50 dark:text-red-300">{{ error }}</p>

      <fieldset v-if="draft.auth_mode !== 'key'">
        <legend class="input-label">{{ t('matureProviders.siteType') }}</legend>
        <div class="grid grid-cols-2 gap-2">
          <label v-for="site in sites" :key="site.value" class="choice" :class="draft.site_type === site.value && 'choice-on'"><input v-model="draft.site_type" type="radio" name="site" :value="site.value" class="sr-only" />{{ site.label }}</label>
        </div>
      </fieldset>
      <div>
        <label class="input-label" for="provider-url">{{ t('matureProviders.url') }}</label>
        <input id="provider-url" ref="urlInput" v-model="draft.base_url" data-testid="provider-url" class="input" :class="shown.url && 'input-error'" inputmode="url" autocomplete="off" placeholder="https://example.com" @blur="tidyURL" />
        <p v-if="shown.url" class="input-error-text">{{ shown.url }}</p>
      </div>
      <div class="grid gap-4 sm:grid-cols-2">
        <div>
          <label class="input-label" for="provider-name">{{ t('matureProviders.name') }}</label>
          <input id="provider-name" v-model="draft.name" data-testid="provider-name" class="input" :class="shown.name && 'input-error'" maxlength="120" autocomplete="off" />
          <p v-if="shown.name" class="input-error-text">{{ shown.name }}</p>
        </div>
        <div>
          <label class="input-label" for="provider-limit">{{ t('matureProviders.maxConcurrency') }}</label>
          <input id="provider-limit" v-model="limit" data-testid="provider-limit" class="input tabular-nums" :class="shown.limit && 'input-error'" inputmode="numeric" autocomplete="off" :placeholder="t('matureProviders.unlimited')" />
          <p v-if="shown.limit" class="input-error-text">{{ shown.limit }}</p>
        </div>
        <p class="input-hint !mt-0 sm:col-span-2">{{ t('matureProviders.connect.limitHelp') }}</p>
      </div>

      <details ref="more" class="group border-t border-gray-100 pt-4 dark:border-dark-700">
        <summary class="flex cursor-pointer list-none items-center gap-1 text-sm font-medium text-gray-700 dark:text-gray-200"><Icon name="chevronRight" size="sm" class="transition-transform group-open:rotate-90 motion-reduce:transition-none" />{{ t('matureProviders.more') }}</summary>
      <fieldset v-if="draft.auth_mode !== 'key'" class="mt-4 space-y-4">
        <legend class="font-medium">
          {{ t(draft.auth_mode === 'key_probe' ? 'matureProviders.keyProbeNote' : 'matureProviders.connect.loginBalance') }}
        </legend>
        <button type="button" class="btn btn-secondary btn-sm" :disabled="saving" @click="switchConfirm = true">{{ t('matureProviders.connect.switchToKey') }}</button>
        <div class="clear-both grid gap-2" :class="modes.length === 3 ? 'grid-cols-3' : 'grid-cols-2'">
          <label v-for="mode in modes" :key="mode" class="choice" :class="draft.auth_mode === mode && 'choice-on'"><input v-model="draft.auth_mode" type="radio" name="auth" :value="mode" class="sr-only" />{{ t(`matureProviders.mode.${mode}`) }}</label>
        </div>
        <div v-if="draft.auth_mode === 'password'">
          <label class="input-label" for="provider-account">{{ t('matureProviders.login') }}</label>
          <input id="provider-account" v-model="draft.account" class="input" :class="shown.account && 'input-error'" autocomplete="off" maxlength="320" data-testid="provider-account" />
          <p v-if="shown.account" class="input-error-text">{{ shown.account }}</p>
        </div>
        <div v-if="draft.site_type === 'newapi' && draft.auth_mode === 'token'">
          <label class="input-label" for="provider-user">{{ t('matureProviders.userID') }}</label>
          <input id="provider-user" v-model="draft.user_id" class="input" autocomplete="off" maxlength="128" />
          <p class="input-hint">{{ t('matureProviders.userIDHelp') }}</p>
        </div>
        <div v-if="draft.auth_mode !== 'key_probe'">
          <label class="input-label" for="provider-secret">{{ t(draft.auth_mode === 'password' ? 'matureProviders.password' : 'matureProviders.token') }}</label>
          <input id="provider-secret" v-model="credential" data-testid="provider-secret" type="password" class="input" autocomplete="new-password" :placeholder="provider?.has_credential ? t('matureProviders.keepCredential') : t('matureProviders.optionalCredential')" />
        </div>
        <div v-if="draft.auth_mode === 'token' && draft.site_type === 'sub2api'">
          <label class="input-label" for="provider-refresh-token">{{ t('matureProviders.refreshToken') }}</label>
          <input id="provider-refresh-token" v-model="refreshToken" type="password" class="input" autocomplete="new-password" />
          <p class="input-hint">{{ t('matureProviders.refreshTokenHelp') }}</p>
        </div>
      </fieldset>

        <div class="mt-4 grid gap-4 sm:grid-cols-2">
          <div>
            <label class="input-label" for="provider-threshold">{{ t('matureProviders.threshold') }}</label>
            <input id="provider-threshold" v-model="threshold" class="input" :class="shown.threshold && 'input-error'" inputmode="decimal" autocomplete="off" />
            <p v-if="shown.threshold" class="input-error-text">{{ shown.threshold }}</p>
          </div>
          <div>
            <label class="input-label" for="provider-interval">{{ t('matureProviders.refreshInterval') }}</label>
            <input id="provider-interval" v-model="interval" class="input" :class="shown.interval && 'input-error'" inputmode="numeric" autocomplete="off" :placeholder="t('matureProviders.intervalOff')" />
            <p v-if="shown.interval" class="input-error-text">{{ shown.interval }}</p>
          </div>
          <label class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-200 sm:col-span-2"><input v-model="draft.suppress_low_balance_alert" type="checkbox" class="h-4 w-4 rounded border-gray-300 text-primary-600" />{{ t('matureProviders.suppress') }}</label>
          <div>
            <label class="input-label" for="provider-cost">{{ t('matureProviders.cost') }}</label>
            <input id="provider-cost" v-model="cost" class="input" :class="shown.cost && 'input-error'" inputmode="decimal" autocomplete="off" />
            <p v-if="shown.cost" class="input-error-text">{{ shown.cost }}</p>
          </div>
          <p class="input-hint self-end sm:pb-3">{{ t('matureProviders.costNote') }}</p>
          <div class="sm:col-span-2">
            <label class="input-label" for="provider-notes">{{ t('matureProviders.notes') }}</label>
            <textarea id="provider-notes" v-model="draft.notes" class="input" maxlength="1000" rows="2" />
          </div>
        </div>
      </details>
    </form>
    <template #footer>
      <div class="flex justify-end gap-3">
        <button type="button" class="btn btn-secondary" :disabled="saving" @click="close">{{ t('matureProviders.cancel') }}</button>
        <button form="provider-form" class="btn btn-primary" :disabled="saving">{{ t(provider ? 'matureProviders.save' : 'matureProviders.saveAndAdd') }}</button>
      </div>
    </template>
  </BaseDialog>
  <ConfirmDialog :show="switchConfirm" :title="t('matureProviders.connect.switchToKey')" :message="t('matureProviders.connect.switchWarning')" danger @cancel="switchConfirm = false" @confirm="switchToKey" />
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { providerInput, saveProvider, type MatureProvider, type ProviderInput } from '@/api/admin/matureProviders'
import { providerErrorText } from '@/utils/providerErrors'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import { upstreamRoot } from './providerDisplay'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{ provider: MatureProvider }>()
const emit = defineEmits<{ close: []; saved: [provider: MatureProvider, created: boolean] }>()
const { t } = useI18n()

const sites = [{ value: 'newapi', label: 'New API' }, { value: 'sub2api', label: 'Sub2API' }] as const
const draft = ref<ProviderInput>(providerInput(props.provider))
const switchConfirm = ref(false)
const text = (value?: number | null) => (value == null ? '' : String(value))
const limit = ref(text(props.provider?.max_concurrency)), cost = ref(text(props.provider?.cost_multiplier))
const threshold = ref(text(props.provider?.low_balance_threshold)), interval = ref(text(props.provider?.refresh_interval_seconds || null))
const credential = ref(''), refreshToken = ref(''), saving = ref(false), error = ref(''), submitted = ref(false)
const urlInput = ref<HTMLInputElement>(), more = ref<HTMLDetailsElement>()

const modes = computed(() => (draft.value.site_type === 'sub2api' ? ['password', 'token', 'key_probe'] as const : ['password', 'token'] as const))
watch(modes, available => { if (draft.value.auth_mode !== 'key' && !(available as readonly string[]).includes(draft.value.auth_mode)) draft.value.auth_mode = 'token' })

function parsedURL() {
  const raw = draft.value.base_url.trim()
  try { return new URL(/^[a-z][a-z\d+.-]*:\/\//i.test(raw) ? raw : `https://${raw}`) } catch { return null }
}
function tidyURL() {
  if (draft.value.auth_mode === 'key') {
    const root = upstreamRoot(draft.value.base_url)
    if (root) {
      draft.value.base_url = root
      if (!draft.value.name.trim()) draft.value.name = new URL(root).host
    }
    return
  }
  const url = draft.value.base_url.trim() && parsedURL()
  if (!url) return
  // People paste the console page they have open; only the site matters.
  draft.value.base_url = url.origin + url.pathname.replace(/\/(console|login|dashboard|admin|keys|token|panel|v1)(\/.*)?$/, '').replace(/\/$/, '')
  if (!draft.value.name.trim()) draft.value.name = url.hostname.replace(/^www\./, '')
}
const amount = (value: string) => value.trim() === '' || (Number.isFinite(Number(value)) && Number(value) >= 0 && Number(value) <= 1e9)
const problems = computed(() => {
  const url = parsedURL(), count = limit.value.trim(), seconds = Number(interval.value.trim() || 0)
  return {
    url: !draft.value.base_url.trim() ? t('matureProviders.urlRequired') : draft.value.auth_mode === 'key' ? (upstreamRoot(draft.value.base_url) ? '' : t('matureProviders.urlInvalid')) : !url || !url.hostname.includes('.') ? t('matureProviders.urlInvalid') : url.protocol !== 'https:' ? t('matureProviders.urlHTTPS') : '',
    name: draft.value.name.trim() ? '' : t('matureProviders.nameRequired'),
    // An empty sign-in is fine; half of one is not.
    account: draft.value.auth_mode === 'password' && !draft.value.account.trim() && (credential.value || props.provider?.auth_mode === 'password') ? t('matureProviders.accountRequired') : '',
    limit: count === '' || (/^\d+$/.test(count) && +count >= 1 && +count <= 1_000_000) ? '' : t('matureProviders.limitInvalid'),
    interval: seconds === 0 || (Number.isInteger(seconds) && seconds >= 30 && seconds <= 86400) ? '' : t('matureProviders.intervalInvalid'),
    threshold: amount(threshold.value) ? '' : t('matureProviders.amountInvalid'),
    cost: amount(cost.value) ? '' : t('matureProviders.amountInvalid')
  }
})
const shown = computed<Partial<typeof problems.value>>(() => (submitted.value ? problems.value : {}))

function close() { if (!saving.value) emit('close') }
function switchToKey() {
  switchConfirm.value = false
  draft.value.auth_mode = 'key'
  credential.value = refreshToken.value = ''
  if (!interval.value) interval.value = '300'
  void save()
}
async function save() {
  if (saving.value) return
  tidyURL()
  submitted.value = true
  error.value = ''
  const wrong = problems.value
  if (Object.values(wrong).some(Boolean)) {
    if ((wrong.interval || wrong.threshold || wrong.cost) && more.value) more.value.open = true
    return
  }
  const value = (raw: string) => (raw.trim() === '' ? null : Number(raw))
  const input: ProviderInput = { ...draft.value, name: draft.value.name.trim(), max_concurrency: Number(limit.value.trim() || 0), refresh_interval_seconds: Number(interval.value.trim() || 0), cost_multiplier: value(cost.value), low_balance_threshold: value(threshold.value) }
  // Without an account there is nothing to sign in with; the server stores that as an empty token.
  if (input.auth_mode === 'password' && !input.account.trim()) input.auth_mode = 'token'
  if (input.auth_mode === 'key_probe' || input.auth_mode === 'key') { input.account = ''; input.user_id = '' }
  else if (credential.value) input[input.auth_mode === 'password' ? 'password' : 'access_token'] = credential.value
  if (refreshToken.value && input.auth_mode === 'token' && input.site_type === 'sub2api') input.refresh_token = refreshToken.value
  saving.value = true
  try { emit('saved', await saveProvider(props.provider?.id ?? null, input), !props.provider) }
  catch (e) { error.value = providerErrorText(e, t) }
  finally { saving.value = false }
}
onMounted(() => { urlInput.value?.focus() })
onBeforeUnmount(() => { credential.value = ''; refreshToken.value = '' })
</script>

<style scoped>
.choice { @apply flex cursor-pointer items-center justify-center rounded-lg border border-gray-200 px-3 py-2 text-center text-sm text-gray-600 transition-colors hover:border-gray-300 dark:border-dark-600 dark:text-gray-300; }
.choice-on { @apply border-primary-600 bg-primary-50 font-medium text-primary-800 dark:border-primary-500 dark:bg-primary-950/40 dark:text-primary-200; }
.choice:focus-within { @apply ring-2 ring-primary-500 ring-offset-1 dark:ring-offset-dark-900; }
</style>
