<template>
  <div class="grid items-start gap-6 lg:grid-cols-5">
    <aside class="space-y-5 lg:col-span-2">
      <section class="card space-y-4 p-6">
        <h2 class="font-semibold text-highlighted">{{ t('companySites.opening.preview') }}</h2>
        <div class="flex items-center gap-3 rounded-xl bg-elevated p-4">
          <img v-if="logo && !invalidLogo" :src="logo" alt="" class="size-12 rounded-xl object-contain" />
          <span v-else class="grid size-12 shrink-0 place-items-center rounded-xl bg-primary-500/10 text-lg font-bold text-primary">{{ previewName.slice(0, 1).toUpperCase() }}</span>
          <div class="min-w-0">
            <p class="truncate font-semibold text-highlighted">{{ previewName }}</p>
            <p class="break-all text-sm text-muted">{{ address || t('companySites.opening.previewAddressPending') }}</p>
          </div>
        </div>
        <p class="text-sm text-muted">{{ t('companySites.opening.feeLabel') }}</p>
        <p class="text-xl font-semibold tabular-nums">{{ config.opening_fee ? formatTeamUsd(config.opening_fee) : t('companySites.opening.feeFree') }}</p>
        <p v-if="config.opening_fee" class="text-sm text-muted">{{ t('companySites.opening.feeHint') }}</p>
        <p v-if="config.opening_fee > 0 && auth.user && auth.user.balance < config.opening_fee" class="input-error-text">
          {{ t('companySites.opening.insufficient') }}
        </p>
      </section>
      <section class="card space-y-4 p-6">
        <h2 class="font-semibold text-highlighted">{{ t('companySites.opening.capabilities') }}</h2>
        <div v-for="key in ['capHosting', 'capBranding', 'capAI', 'capDomain']" :key="key" class="flex gap-3">
          <Icon name="checkCircle" class="mt-0.5 shrink-0 text-primary" />
          <div>
            <p class="font-medium">{{ t(`companySites.opening.${key}`) }}</p>
            <p class="text-sm text-muted">{{ t(`companySites.opening.${key}Desc`) }}</p>
          </div>
        </div>
      </section>
    </aside>
    <form class="card space-y-5 p-6 lg:col-span-3" novalidate @submit.prevent="submit">
      <h2 class="font-semibold text-highlighted">{{ t('companySites.opening.formTitle') }}</h2>
      <div>
        <label for="site-name" class="input-label">{{ t('companySites.name') }}</label>
        <input id="site-name" v-model="name" required class="input" :aria-invalid="!!nameError" aria-describedby="name-error" />
        <p id="name-error" class="input-error-text" aria-live="polite">{{ nameError }}</p>
      </div>
      <SubsiteLogoField v-model="logo" v-model:invalid="invalidLogo" />
      <fieldset class="space-y-3">
        <legend class="input-label">{{ t('companySites.opening.domainMode') }}</legend>
        <div class="flex flex-wrap gap-3">
          <label v-for="mode in modes" :key="mode.key" class="flex cursor-pointer items-center gap-2 rounded-lg border px-3 py-2 text-sm"
            :class="domainMode === mode.key ? 'border-primary-500 bg-primary-500/5' : 'border-default'">
            <input v-model="domainMode" type="radio" name="domain-mode" :value="mode.key" />{{ t(`companySites.opening.${mode.label}`) }}
          </label>
        </div>
        <template v-if="domainMode === 'platform'">
          <div class="grid gap-3 sm:grid-cols-2">
            <label class="input-label">{{ t('companySites.opening.prefix') }}
              <input v-model.trim="prefix" name="platform_prefix" class="input mt-2" autocomplete="off" :aria-invalid="!!domainError" />
            </label>
            <label class="input-label">{{ t('companySites.opening.suffix') }}
              <select v-model="suffix" class="input mt-2"><option v-for="item in suffixes" :key="item">{{ item }}</option></select>
            </label>
          </div>
          <p class="text-xs text-muted">{{ t('companySites.opening.prefixHint', { min: config.platform_prefix_min_length }) }}</p>
        </template>
        <template v-else-if="domainMode === 'custom'">
          <input v-model.trim="customDomain" name="custom_domain" class="input" :aria-label="t('companySites.domain')"
            :aria-invalid="!!domainError" :placeholder="t('companySites.domainExample')" />
          <p class="text-xs text-muted">{{ t('companySites.opening.customDomainHint') }}</p>
        </template>
        <p v-if="domainError" class="input-error-text" aria-live="polite">{{ domainError }}</p>
      </fieldset>
      <fieldset>
        <legend class="input-label">{{ t('companySites.opening.declarationTitle') }}</legend>
        <label v-for="(_, index) in checks" :key="index" class="mb-2 flex items-start gap-2 text-sm">
          <input v-model="checks[index]" type="checkbox" class="mt-1" required />{{ t(`companySites.opening.declaration${index + 1}`) }}
        </label>
        <p v-if="!agreed" class="input-error-text">{{ t('companySites.opening.agreeRequired') }}</p>
      </fieldset>
      <CaptchaChallenge v-if="turnstile || tencent || aliyun" ref="captcha" :turnstile-enabled="turnstile"
        :turnstile-site-key="settings?.turnstile_site_key || ''" :tencent-enabled="tencent"
        :tencent-app-id="settings?.tencent_captcha_app_id || ''" :tencent-region="settings?.tencent_captcha_region"
        :aliyun-enabled="aliyun" :aliyun-scene-id="settings?.aliyun_captcha_scene_id"
        :aliyun-prefix="settings?.aliyun_captcha_prefix" :aliyun-region="settings?.aliyun_captcha_region"
        @verify="token = $event" @expire="token = ''" @error="token = ''" />
      <p v-if="turnstile && !token" class="input-error-text">{{ t('companySites.opening.captchaRequired') }}</p>
      <p v-if="error" role="alert" class="input-error-text">{{ error }}</p>
      <button class="btn btn-primary w-full" :disabled="busy || !valid">
        {{ t(busy ? 'common.submitting' : 'companySites.opening.submit') }}
      </button>
    </form>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore, useAuthStore } from '@/stores'
import { subsitesAPI, type SubsiteCreatePayload, type SubsiteOpeningConfig, type SubsiteOpeningResult } from '@/api/subsites'
import { extractTeamErrorMessage, formatTeamUsd } from '@/utils/teamFormat'
import Icon from '@/components/icons/Icon.vue'
import CaptchaChallenge from '@/components/CaptchaChallenge.vue'
import SubsiteLogoField from './SubsiteLogoField.vue'
import { validDomain } from './validation'

const props = defineProps<{ config: SubsiteOpeningConfig }>()
const busy = defineModel<boolean>('busy', { required: true })
const emit = defineEmits<{ opened: [result: SubsiteOpeningResult] }>()
const { t } = useI18n()
const app = useAppStore()
const auth = useAuthStore()
const name = ref('')
const logo = ref('')
const invalidLogo = ref(false)
const checks = ref([false, false, false])
const agreed = computed(() => checks.value.every(Boolean))
const suffixes = props.config.platform_domain_suffixes ?? []
const modes = [
  { key: 'platform', label: 'domainPlatform' }, { key: 'custom', label: 'domainCustom' }, { key: 'none', label: 'domainLater' }
].filter(mode => mode.key !== 'platform' || suffixes.length)
const domainMode = ref<SubsiteCreatePayload['domain_mode']>(suffixes.length ? 'platform' : 'custom')
const prefix = ref('')
const suffix = ref(suffixes[0])
const customDomain = ref('')
const error = ref('')
const serverDomainError = ref('')
const previewName = computed(() => name.value.trim() || t('companySites.opening.previewNamePlaceholder'))
const address = computed(() => domainMode.value === 'platform' && prefix.value ? `${prefix.value}.${suffix.value}`
  : domainMode.value === 'custom' ? customDomain.value : '')
const nameError = computed(() => !name.value.trim() || Array.from(name.value.trim()).length > 100
  ? t('companySites.opening.invalidName') : '')
watch([domainMode, prefix, suffix, customDomain], () => { serverDomainError.value = '' })
const domainError = computed(() => {
  if (serverDomainError.value) return serverDomainError.value
  if (domainMode.value === 'custom' && !validDomain(customDomain.value)) return t('companySites.opening.invalidDomain')
  if (domainMode.value !== 'platform') return ''
  const min = props.config.platform_prefix_min_length
  if (prefix.value.length < min) return t('companySites.opening.prefixTooShort', { min })
  if (!/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(prefix.value)) return t('companySites.opening.invalidPrefix')
  if (props.config.platform_reserved_prefixes?.includes(prefix.value)) return t('companySites.opening.prefixReserved')
  return suffix.value ? '' : t('companySites.opening.suffix')
})

const settings = computed(() => app.cachedPublicSettings)
const turnstile = computed(() => !!(settings.value?.turnstile_enabled && settings.value.turnstile_site_key))
const tencent = computed(() => !!(settings.value?.tencent_captcha_enabled && settings.value.tencent_captcha_app_id))
const aliyun = computed(() => !!(settings.value?.aliyun_captcha_enabled && settings.value.aliyun_captcha_scene_id && settings.value.aliyun_captcha_prefix))
const captcha = ref<InstanceType<typeof CaptchaChallenge>>()
const token = ref('')
const valid = computed(() => !nameError.value && !invalidLogo.value && !domainError.value && agreed.value && (!turnstile.value || token.value))

async function submit() {
  if (busy.value || !valid.value) return
  busy.value = true
  error.value = ''
  try {
    const payload: SubsiteCreatePayload = { site_name: name.value.trim(), domain_mode: domainMode.value }
    if (logo.value) payload.logo_url = logo.value
    if (domainMode.value === 'custom') payload.custom_domain = customDomain.value
    if (domainMode.value === 'platform') {
      payload.platform_prefix = prefix.value
      payload.platform_suffix = suffix.value
    }
    if (turnstile.value) payload.turnstile_token = token.value
    else if (tencent.value || aliyun.value) {
      const proof = await captcha.value?.verifyAction()
      if (!proof) {
        error.value = t('companySites.opening.captchaRequired')
        return
      }
      if (tencent.value) {
        payload.tencent_ticket = proof.token
        payload.tencent_randstr = proof.randstr
      } else payload.turnstile_token = proof.token
    }
    emit('opened', await subsitesAPI.create(payload))
  } catch (failure) {
    const { reason, metadata } = failure as { reason?: string; metadata?: Record<string, string> }
    if (metadata?.platform_prefix || metadata?.platform_suffix || metadata?.custom_domain || reason === 'SUBSITE_DOMAIN_TAKEN') {
      serverDomainError.value = t('companySites.opening.domainUnavailable')
    } else if (metadata?.logo_url) invalidLogo.value = true
    else if (metadata?.captcha) error.value = t('companySites.opening.captchaRequired')
    else if (reason === 'SUBSITE_INSUFFICIENT_BALANCE') error.value = t('companySites.opening.insufficient')
    else error.value = extractTeamErrorMessage(failure, t('common.error'))
    captcha.value?.reset()
    token.value = ''
  } finally {
    busy.value = false
  }
}
</script>
