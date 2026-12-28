<template>
  <section class="card space-y-4 p-5">
    <header class="flex flex-wrap items-center justify-between gap-3">
      <h2 class="text-lg font-semibold">{{ t('supplierPortal.productCatalog') }}</h2>
      <button type="button" class="btn btn-secondary" @click="startCreate">{{ t('supplierPortal.addProduct') }}</button>
    </header>
    <form v-if="editing" class="grid gap-3 md:grid-cols-3" @submit.prevent="save">
      <label class="input-label">{{ t('supplierPortal.product') }}<input v-model.trim="editing.name" class="input mt-1" required maxlength="120" /></label>
      <label class="input-label">{{ t('supplierPortal.platform') }}<input v-model.trim="editing.platform" class="input mt-1" maxlength="64" /></label>
      <label class="input-label">{{ t('supplierPortal.type') }}<input v-model.trim="editing.account_type" class="input mt-1" maxlength="64" /></label>
      <label class="input-label">{{ t('supplierPortal.planKey') }}<select v-model="editing.plan_key" class="input mt-1"><option value="">—</option><option>plan_type</option><option>subscription_type</option></select></label>
      <label class="input-label">{{ t('supplierPortal.planValue') }}<input v-model.trim="editing.plan_value" class="input mt-1" maxlength="120" /></label>
      <label class="input-label">{{ t('supplierPortal.settlementRate') }}<input v-model.number="editing.rate" class="input mt-1" type="number" min="0" step="any" required /></label>
      <label class="flex items-center gap-2"><input v-model="editing.enabled" type="checkbox" />{{ t('supplierPortal.active') }}</label>
      <div class="flex gap-2"><button class="btn btn-primary" :disabled="busy">{{ t('common.save') }}</button><button type="button" class="btn btn-secondary" @click="editing = null">{{ t('common.cancel') }}</button></div>
    </form>
    <p v-if="failed" role="alert" class="text-sm text-red-600">{{ t('supplierPortal.error') }}</p>
    <div class="overflow-x-auto">
      <table class="w-full text-left text-sm"><thead><tr><th class="p-2">{{ t('supplierPortal.product') }}</th><th class="p-2">{{ t('supplierPortal.matchRule') }}</th><th class="p-2">{{ t('supplierPortal.settlementRate') }}</th><th class="p-2">{{ t('supplierPortal.active') }}</th><th class="p-2"></th></tr></thead>
        <tbody><tr v-for="product in products" :key="product.id" class="border-t"><td class="p-2">{{ product.name }}</td><td class="p-2">{{ [product.platform, product.account_type, product.plan_key && `${product.plan_key}=${product.plan_value}`].filter(Boolean).join(' · ') || '—' }}</td><td class="p-2">{{ product.rate }}x</td><td class="p-2">{{ product.enabled ? t('supplierPortal.active') : t('supplierPortal.disabled') }}</td><td class="space-x-2 p-2"><button class="btn btn-secondary text-xs" @click="startEdit(product)">{{ t('common.edit') }}</button><button class="btn btn-secondary text-xs text-red-600" @click="remove(product)">{{ t('common.delete') }}</button></td></tr><tr v-if="!products.length"><td colspan="5" class="p-3 text-gray-500">{{ t('common.noData') }}</td></tr></tbody>
      </table>
    </div>
  <TotpStepUpDialog :controller="stepUp" />
  </section>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '@/api/client'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { useSupplierMutation } from './useSupplierMutation'
import { useAppStore } from '@/stores/app'

interface RateProduct { id: number; name: string; platform: string; account_type: string; plan_key: string; plan_value: string; rate: number; enabled: boolean }
const { t } = useI18n()
const app = useAppStore()
const { busy, run, stepUp } = useSupplierMutation()
const products = ref<RateProduct[]>([])
const editing = ref<(Omit<RateProduct, 'id'> & { id?: number }) | null>(null)
const failed = ref(false)

async function load() {
  try { products.value = (await api.get<{ items: RateProduct[] }>('/admin/supplier-rate-products')).data.items ?? []; failed.value = false }
  catch { failed.value = true }
}
function startCreate() { editing.value = { name: '', platform: '', account_type: '', plan_key: '', plan_value: '', rate: 0, enabled: true } }
function startEdit(product: RateProduct) { editing.value = { ...product } }
async function save() {
  if (!editing.value) return
  const item = { ...editing.value }
  const ok = await run(() => item.id ? api.put(`/admin/supplier-rate-products/${item.id}`, item) : api.post('/admin/supplier-rate-products', item))
  if (ok) { editing.value = null; await load(); app.showSuccess(t('supplierPortal.catalogSaved')) }
}
async function remove(product: RateProduct) {
  if (!window.confirm(t('supplierPortal.deleteProductConfirm', { name: product.name }))) return
  if (await run(() => api.delete(`/admin/supplier-rate-products/${product.id}`))) { await load(); app.showSuccess(t('supplierPortal.catalogSaved')) }
}
onMounted(load)
</script>
