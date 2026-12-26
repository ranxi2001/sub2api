<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api'
import type { LiandongOverride, LiandongProbeResult } from '@/api/admin/settings'
import type { Proxy } from '@/types'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import ProxySelector from '@/components/common/ProxySelector.vue'
import Toggle from '@/components/common/Toggle.vue'
import { liandongPayload, type LiandongForm } from './liandongForm'

defineProps<{ proxies: Proxy[]; userId?: number | null }>()
const form = defineModel<LiandongForm>({ required: true })
const { t } = useI18n()
const label = (key: string) => t('admin.settings.payment.liandong.' + key)
const secrets = [
  { name: 'Merchant-Token', key: 'liandong_merchant_token', clear: 'liandong_clear_merchant_token', configured: 'liandong_merchant_token_configured' },
  { name: 'Cookie', key: 'liandong_merchant_cookie', clear: 'liandong_clear_merchant_cookie', configured: 'liandong_merchant_cookie_configured' },
] as const
const result = ref<LiandongProbeResult>()
const busy = ref(false)
const error = ref('')
const updated = ref<number>()
const products = computed(() => result.value?.shop_products ?? [])
function importProducts() {
  const rows = form.value.liandong_goods_map
  for (const product of products.value) {
    if (rows.some(row => row.goods_key === product.goods_key)) continue
    rows.push({ goods_key: product.goods_key, face: product.suggested_face ?? 0 })
  }
}

let revision = 0
watch(() => [form.value, form.value.liandong_shop_url, form.value.liandong_proxy_url, form.value.liandong_proxy_id,
  ...secrets.flatMap(s => [form.value[s.key], form.value[s.clear]])], () => {
  revision++
  result.value = undefined
  error.value = ''
  updated.value = undefined
})

async function run(sync: boolean) {
  if (busy.value) return
  const current = revision
  const data = liandongPayload(form.value)
  const input: LiandongOverride = {
    shop_url: data.liandong_shop_url,
    merchant_token: data.liandong_merchant_token,
    merchant_cookie: data.liandong_merchant_cookie,
    clear_merchant_token: data.liandong_clear_merchant_token,
    clear_merchant_cookie: data.liandong_clear_merchant_cookie,
    proxy_id: data.liandong_proxy_id,
    proxy_url: data.liandong_proxy_url,
    goods_map: data.liandong_goods_map,
    sync_pricing: data.liandong_sync_pricing,
  }
  busy.value = true
  error.value = ''
  updated.value = undefined
  result.value = undefined
  try {
    if (sync) {
      const response = await adminAPI.settings.syncLiandongPricing(input)
      if (current === revision) updated.value = response.updated
    } else {
      const response = await adminAPI.settings.probeLiandong(input)
      if (current === revision) result.value = response
    }
  } catch (e) {
    if (current === revision) error.value = (e as Error)?.message || label('failed')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="card space-y-5 p-6">
    <div class="flex items-center justify-between gap-4">
      <div class="flex items-center gap-2">
        <h2 id="ld-title" class="font-medium text-gray-900 dark:text-white">{{ label('title') }}</h2>
        <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.liandongDirectPayment" :user-id="userId" />
      </div>
      <Toggle v-model="form.liandong_enabled" aria-labelledby="ld-title" />
    </div>
    <div class="grid gap-4 md:grid-cols-2">
      <label class="input-label">{{ label('name') }}
        <input v-model.trim="form.liandong_display_name" maxlength="32" class="input" />
      </label>
      <label class="input-label">{{ label('shop') }}
        <input v-model.trim="form.liandong_shop_url" type="url" class="input" placeholder="https://example.com/shop/YOUR_TOKEN" />
      </label>
      <div>
        <span class="input-label">{{ label('proxy') }}</span>
        <ProxySelector :model-value="form.liandong_proxy_id || null" :proxies="proxies"
          @update:model-value="form.liandong_proxy_id = $event ?? 0" />
      </div>
      <label class="input-label">{{ label('custom') }}
        <input v-model.trim="form.liandong_proxy_url" data-testid="ld-proxy" class="input" type="password"
          autocomplete="new-password" placeholder="socks5h://host:port" />
      </label>
      <p class="text-xs text-gray-500 md:col-span-2">{{ label('proxyHint') }}</p>
      <div v-for="s in secrets" :key="s.key">
        <label class="input-label" :for="s.key">{{ s.name }}
          <span class="ml-2 rounded bg-gray-100 px-2 py-1 text-xs dark:bg-dark-700">
            {{ label(form[s.clear] ? 'clearing' : form[s.configured] ? 'configured' : 'missing') }}
          </span>
        </label>
        <div class="flex gap-2">
          <input :id="s.key" v-model="form[s.key]" type="password" autocomplete="new-password"
            class="input min-w-0" :disabled="form[s.clear]" />
          <button type="button" class="btn btn-secondary shrink-0"
            @click="form[s.key] = ''; form[s.clear] = !form[s.clear]">{{ label(form[s.clear] ? 'undo' : 'clear') }}</button>
        </div>
      </div>
      <p class="text-xs text-gray-500 md:col-span-2">{{ label('secretHint') }}</p>
    </div>
    <div class="flex items-center justify-between gap-3">
      <span id="ld-sync">{{ label('auto') }}</span>
      <Toggle v-model="form.liandong_sync_pricing" aria-labelledby="ld-sync" />
    </div>
    <div class="space-y-2">
      <h3 class="font-medium">{{ label('mapping') }}</h3>
      <div v-for="(row, i) in form.liandong_goods_map" :key="i" class="flex gap-2">
        <input v-model.trim="row.goods_key" class="input min-w-0" placeholder="goods_key" aria-label="goods_key" required />
        <input v-model.number="row.face" type="number" class="input w-28" min="1" step="1" required
          :placeholder="label('face')" :aria-label="label('face')" />
        <button type="button" class="btn btn-secondary shrink-0" @click="form.liandong_goods_map.splice(i, 1)">{{ label('remove') }}</button>
      </div>
      <button type="button" class="btn btn-secondary" @click="form.liandong_goods_map.push({ goods_key: '', face: 0 })">{{ label('add') }}</button>
    </div>
    <div class="flex flex-wrap gap-2">
      <button type="button" data-testid="ld-probe" class="btn btn-secondary" :disabled="busy" @click="run(false)">{{ label('probe') }}</button>
      <button type="button" data-testid="ld-sync" class="btn btn-secondary" :disabled="busy" @click="run(true)">{{ label('sync') }}</button>
    </div>
    <p v-if="busy" role="status">{{ t('common.processing') }}</p>
    <p v-if="error" role="alert" class="text-red-600">{{ error }}</p>
    <p v-if="updated !== undefined" role="status">{{ t('admin.settings.payment.liandong.updated', { count: updated }) }}</p>
    <div v-if="result" class="space-y-2 break-words rounded-lg bg-gray-50 p-4 text-sm dark:bg-dark-800" role="status">
      <p :class="result.ok ? 'text-emerald-600' : 'text-red-600'">{{ result.status }} · {{ result.message }}</p>
      <p>{{ label('proxy') }} · {{ result.proxy_mode }} {{ result.proxy_summary }}</p>
      <p>{{ label('merchant') }} · {{ label(result.merchant_ready ? 'online' : 'offline') }} {{ result.merchant_user }}</p>
      <p>{{ label('channel') }} · {{ result.channel_id ?? '—' }} · {{ result.channel_rate }}% · {{ label('fee') }} {{ result.fee_rate }}%</p>
      <p>{{ label('faces') }} · {{ result.faces?.join(', ') || '—' }}</p>
      <template v-if="products.length">
        <p v-for="item in products" :key="item.goods_key">
          {{ item.name }} ({{ item.goods_key }}) · ¥{{ item.price }} · {{ label('stock') }} {{ item.stock }} · {{ label('face') }} {{ item.suggested_face ?? '—' }}
        </p>
        <button type="button" class="btn btn-secondary" data-testid="ld-import" @click="importProducts">{{ label('import') }}</button>
      </template>
    </div>
  </section>
</template>
