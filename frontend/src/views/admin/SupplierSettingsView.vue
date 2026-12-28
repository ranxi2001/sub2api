<template>
  <AppLayout>
    <div class="space-y-5">
      <h1 class="flex items-center gap-2 text-2xl font-bold">{{ t('supplierPortal.settings') }} <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.supplierRateCatalog" :user-id="authStore.user?.id" /></h1>
      <SupplierInvite />
      <SupplierRateProducts />
      <div v-if="failed" role="alert" class="flex items-center gap-3 text-red-600">
        {{ t('supplierPortal.error') }}
        <button class="btn btn-secondary" @click="load">{{ t('common.retry') }}</button>
      </div>
      <p v-else-if="!settings" role="status">{{ t('common.loading') }}</p>
      <form v-else @submit.prevent="save">
        <fieldset class="min-w-0 space-y-5" :disabled="busy">
          <section class="card divide-y divide-gray-100 dark:divide-dark-700">
            <header class="flex flex-wrap items-center justify-between gap-3 p-5">
              <h2 class="text-lg font-semibold">{{ t('supplierPortal.rules') }}</h2>
              <button type="button" class="btn btn-secondary" @click="settings.rules.push({ platform: '', model_pattern: '', group_ids: [] })">
                + {{ t('supplierPortal.addRule') }}
              </button>
            </header>
            <datalist id="supplier-platforms"><option v-for="platform in platforms" :key="platform" :value="platform" /></datalist>
            <div v-for="(rule, index) in settings.rules" :key="index" class="grid items-start gap-4 p-5 lg:grid-cols-[1fr_1.4fr_2fr_auto]">
              <label class="input-label">{{ t('supplierPortal.platform') }}
                <input v-model.trim="rule.platform" class="input mt-2" list="supplier-platforms" required />
              </label>
              <label class="input-label">{{ t('supplierPortal.pattern') }}
                <input v-model.trim="rule.model_pattern" class="input mt-2" :placeholder="t('supplierPortal.patternHint')" />
              </label>
              <GroupSelector v-model="rule.group_ids" :groups="groups" :label="t('supplierPortal.targets')" />
              <button type="button" class="btn btn-secondary text-red-600 lg:mt-7" @click="settings.rules.splice(index, 1)">{{ t('common.remove') }}</button>
            </div>
            <p v-if="!settings.rules.length" class="p-5 text-sm text-gray-500">{{ t('common.noData') }}</p>
          </section>
          <section class="card space-y-4 p-5">
            <h2 class="text-lg font-semibold">{{ t('supplierPortal.overrides') }}</h2>
            <div class="grid items-start gap-4 lg:grid-cols-[1fr_2fr_auto]">
              <label class="input-label">{{ t('supplierPortal.supplier') }}
                <select v-model="selected" class="input mt-2">
                  <option value="" disabled>{{ t('supplierPortal.choose') }}</option>
                  <option v-for="supplier in suppliers" :key="supplier.id" :value="String(supplier.id)">{{ supplier.name }} · #{{ supplier.id }}</option>
                </select>
              </label>
              <GroupSelector v-if="selected" :key="selected" :groups="groups" :label="t('supplierPortal.targets')"
                :model-value="settings.overrides[selected] ?? []" @update:model-value="updateOverride" />
              <button v-if="selected && settings.overrides[selected]" type="button" class="btn btn-secondary lg:mt-7" @click="clearOverride(selected)">{{ t('supplierPortal.clearOverride') }}</button>
            </div>
            <div v-if="Object.keys(settings.overrides).length" class="flex flex-wrap gap-2">
              <button v-for="(ids, supplierId) in settings.overrides" :key="supplierId" type="button" class="badge badge-primary" @click="selected = String(supplierId)">
                {{ names.get(Number(supplierId)) ?? `#${supplierId}` }} · {{ ids.length }}
              </button>
            </div>
          </section>
          <div class="flex items-center justify-end gap-3">
            <p v-if="invalid" class="text-sm text-amber-600">{{ t('supplierPortal.ruleRequired') }}</p>
            <button class="btn btn-primary" :disabled="invalid">{{ t('common.save') }}</button>
          </div>
        </fieldset>
      </form>
      <TotpStepUpDialog :controller="stepUp" />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '@/api/client'
import { getAllIncludingInactive } from '@/api/admin/groups'
import { listSuppliers, type Supplier, type SupplierSettings } from '@/api/admin/suppliers'
import type { AdminGroup } from '@/types'
import AppLayout from '@/components/layout/AppLayout.vue'
import SupplierInvite from '@/components/admin/supplier/SupplierInvite.vue'
import SupplierRateProducts from '@/components/admin/supplier/SupplierRateProducts.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import { useSupplierMutation } from '@/components/admin/supplier/useSupplierMutation'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import GroupSelector from '@/components/common/GroupSelector.vue'
import { useAppStore } from '@/stores/app'

const { t } = useI18n()
const app = useAppStore()
const authStore = useAuthStore()
const { busy, stepUp, run } = useSupplierMutation()
const settings = ref<SupplierSettings>()
const groups = ref<AdminGroup[]>([])
const suppliers = ref<Supplier[]>([])
const selected = ref('')
const failed = ref(false)
const platforms = computed(() => [...new Set(groups.value.map(group => group.platform))])
const names = computed(() => new Map(suppliers.value.map(supplier => [supplier.id, supplier.name])))
const invalid = computed(() => settings.value?.rules.some(rule => !rule.platform || !rule.group_ids.length))

async function load() {
  failed.value = false
  try {
    const [response, allGroups, profiles] = await Promise.all([
      api.get<SupplierSettings>('/admin/supplier-settings'), getAllIncludingInactive(), listSuppliers()
    ])
    groups.value = allGroups
    suppliers.value = profiles
    settings.value = response.data
  } catch { failed.value = true }
}

function clearOverride(id: string) {
  if (settings.value) delete settings.value.overrides[id]
}

function updateOverride(ids: number[]) {
  if (!settings.value || !selected.value) return
  if (ids.length) settings.value.overrides[selected.value] = ids
  else clearOverride(selected.value)
}

async function save() {
  if (!settings.value || invalid.value) return
  if (await run(() => api.put('/admin/supplier-settings', settings.value))) {
    app.showSuccess(t('supplierPortal.reevaluated'))
  }
}

onMounted(load)
</script>
