<template>
  <SubsitePage v-bind="page" section="settings" :description="t(page.site ? 'companySites.settingsHint' : 'companySites.description')" @refresh="refresh">
    <template v-if="page.site">
      <section class="card grid gap-5 p-6 sm:grid-cols-3">
        <div class="min-w-0">
          <p class="text-sm text-muted">{{ t('companySites.name') }} · #{{ page.site.id }}</p>
          <h2 class="mt-2 break-words text-xl font-semibold text-highlighted">{{ page.site.site_name }}</h2>
          <p class="break-words text-sm text-muted">{{ page.site.site_subtitle }}</p>
        </div>
        <div>
          <p class="mb-2 text-sm text-muted">{{ t('common.status') }}</p>
          <span class="badge" :class="page.site.status === 'active' ? 'badge-success' : 'badge-warning'">
            {{ t(`companySites.status.${page.site.status}`) }}
          </span>
          <p v-if="['charged', 'refunded'].includes(page.site.opening_fee_status)" class="mt-2 text-sm tabular-nums text-muted">
            {{ t(`companySites.feeStatus.${page.site.opening_fee_status}`) }} · {{ formatTeamUsd(page.site.opening_fee_amount) }}
          </p>
        </div>
        <div>
          <p class="mb-2 text-sm text-muted">{{ t('companySites.domains') }}</p>
          <p class="break-all font-medium">{{ domainSummary || t('companySites.opening.previewAddressPending') }}</p>
        </div>
      </section>

      <form v-if="brand" class="card" @submit.prevent="saveBrand">
        <h2 class="card-header font-semibold text-highlighted">{{ t('companySites.brand') }}</h2>
        <fieldset class="card-body grid gap-5 sm:grid-cols-2" :disabled="page.busy || closed">
          <label class="input-label">{{ t('companySites.name') }}
            <input v-model="brand.site_name" required maxlength="100" class="input mt-2" />
            <span v-if="!brand.site_name.trim()" class="input-error-text">{{ t('companySites.opening.invalidName') }}</span>
          </label>
          <label class="input-label">{{ t('companySites.subtitle') }}
            <input v-model="brand.site_subtitle" maxlength="200" class="input mt-2" />
          </label>
          <SubsiteLogoField v-model="brand.logo_url" v-model:invalid="invalidLogo" />
          <div class="space-y-4">
            <label class="input-label">{{ t('companySites.contact') }}
              <input v-model.trim="brand.contact_url" type="url" class="input mt-2" />
              <span v-if="!validBrandUrl(brand.contact_url)" class="input-error-text">{{ t('companySites.invalidContact') }}</span>
            </label>
            <label class="input-label">{{ t('companySites.footer') }}
              <input v-model="brand.footer_text" maxlength="500" class="input mt-2" />
            </label>
          </div>
          <div class="flex justify-end sm:col-span-2">
            <button class="btn btn-primary" :disabled="!brand.site_name.trim() || invalidLogo || !validBrandUrl(brand.contact_url)">{{ t('common.save') }}</button>
          </div>
        </fieldset>
      </form>

      <section class="card">
        <h2 class="card-header font-semibold text-highlighted">{{ t('companySites.domains') }}</h2>
        <div class="card-body space-y-5">
          <form class="flex flex-wrap items-start gap-3" @submit.prevent="addDomain">
            <div class="min-w-48 flex-1">
              <input v-model.trim="domain" required class="input" :placeholder="t('companySites.domainExample')" :aria-label="t('companySites.domain')" />
              <p v-if="domain && !validDomain(domain)" class="input-error-text">{{ t('companySites.opening.invalidDomain') }}</p>
            </div>
            <button class="btn btn-primary" :disabled="page.busy || closed || !validDomain(domain)">{{ t('companySites.addDomain') }}</button>
          </form>
          <div v-if="receipt?.verification_token" role="status" class="rounded-xl bg-elevated p-4 text-sm">
            <p>{{ t('companySites.dnsHint') }}</p>
            <code class="mt-2 block break-all">_sub2api-verification.{{ receipt.domain }} TXT {{ receipt.verification_token }}</code>
          </div>
          <ul v-if="domains.length" class="divide-y divide-gray-100 dark:divide-dark-700">
            <li v-for="item in domains" :key="item.id" class="flex flex-wrap items-center justify-between gap-3 py-3">
              <div>
                <p class="break-all font-medium">{{ item.domain }}</p>
                <p class="mt-1 text-xs text-muted">{{ t(item.kind === 'platform' ? 'companySites.opening.domainPlatform' : 'companySites.opening.domainCustom') }}</p>
              </div>
              <div class="flex items-center gap-3">
                <span class="badge" :class="['verified', 'active'].includes(item.status) ? 'badge-success' : 'badge-gray'">{{ t(`companySites.domainStatus.${item.status}`) }}</span>
                <button class="btn btn-secondary" :disabled="page.busy || closed || item.status === 'revoked'" @click="verify(item.id)">{{ t('companySites.verify') }}</button>
              </div>
            </li>
          </ul>
          <p v-else class="rounded-xl bg-elevated p-4 text-center text-sm text-muted">{{ t('companySites.noDomains') }}</p>
          <SubsiteDomainGuidePanel variant="provider-steps" :provider="provider" :domain="domain || receipt?.domain || domains[0]?.domain || t('companySites.domainExample')"
            cname-target="" @select-provider="provider = $event" />
          <p class="text-sm text-muted">{{ t('companySites.tlsHint') }}</p>
        </div>
      </section>
    </template>
    <SubsiteOpeningForm v-else-if="config?.enabled" v-model:busy="page.busy" :config="config" @opened="opened" />
    <div v-else class="card"><EmptyState :title="t('companySites.opening.unavailable')" /></div>
  </SubsitePage>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores'
import { subsitesAPI, type SubsiteBrand, type SubsiteDomain, type SubsiteOpeningConfig, type SubsiteOpeningResult } from '@/api/subsites'
import { formatTeamUsd } from '@/utils/teamFormat'
import EmptyState from '@/components/common/EmptyState.vue'
import SubsiteDomainGuidePanel from '@/components/user/subsite/SubsiteDomainGuidePanel.vue'
import SubsiteLogoField from '@/components/user/subsite/SubsiteLogoField.vue'
import SubsiteOpeningForm from '@/components/user/subsite/SubsiteOpeningForm.vue'
import SubsitePage from '@/components/user/subsite/SubsitePage.vue'
import { useSubsitePage } from '@/components/user/subsite/useSubsitePage'
import { validBrandUrl, validDomain } from '@/components/user/subsite/validation'

const { t } = useI18n()
const app = useAppStore()
const config = ref<SubsiteOpeningConfig>()
const brand = ref<SubsiteBrand>()
const invalidLogo = ref(false)
const domains = ref<SubsiteDomain[]>([])
const domain = ref('')
const provider = ref<'cloudflare' | 'aliyun' | 'dnspod' | 'other'>('other')
const receipt = ref<SubsiteDomain>()
const domainSummary = computed(() => domains.value.filter(item => item.status !== 'revoked').map(item => item.domain).join(', '))
const { page, refresh, action } = useSubsitePage(async site => {
  if (site) {
    brand.value = brandFields(site)
    domains.value = await subsitesAPI.domains(site.id)
    if (!domains.value.some(item => item.id === receipt.value?.id && item.status === 'pending')) receipt.value = undefined
  } else {
    const [opening] = await Promise.all([subsitesAPI.openingConfig(), app.fetchPublicSettings()])
    config.value = opening
  }
})
const closed = computed(() => page.site?.status === 'closed')

function brandFields({ site_name, site_subtitle, logo_url, contact_url, footer_text }: SubsiteBrand) {
  return { site_name, site_subtitle, logo_url, contact_url, footer_text }
}

function opened(result: SubsiteOpeningResult) {
  page.site = result.site
  brand.value = brandFields(result.site)
  domains.value = result.domain ? [result.domain] : []
  receipt.value = result.domain
  app.showSuccess(t('companySites.opening.submitted'))
}

function saveBrand() {
  if (!brand.value || !page.site) return
  const data = { ...brand.value, site_name: brand.value.site_name.trim() }
  action(async id => {
    await subsitesAPI.brand(id, data)
    if (page.site) Object.assign(page.site, data)
  })
}

function addDomain() {
  if (!validDomain(domain.value)) return
  action(async id => {
    receipt.value = await subsitesAPI.addDomain(id, domain.value)
    domain.value = ''
    domains.value = await subsitesAPI.domains(id)
  })
}

function verify(domainId: number) {
  action(async id => {
    await subsitesAPI.verify(id, domainId)
    if (receipt.value?.id === domainId) receipt.value = undefined
    domains.value = await subsitesAPI.domains(id)
  })
}
</script>
