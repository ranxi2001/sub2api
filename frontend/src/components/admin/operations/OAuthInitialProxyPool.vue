<template>
  <fieldset class="space-y-3" data-testid="initial-proxy-pool">
    <div class="flex items-center gap-2">
      <label class="flex items-center gap-2 text-sm"><input :checked="enabled" type="checkbox" data-testid="auto-proxy-enabled" @change="emit('update:enabled', ($event.target as HTMLInputElement).checked)" />{{ t('autoConfig.staticProxy.enable') }}</label>
      <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.oauthInitialStaticProxy" :user-id="userId" />
      <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.oauthDailyProxyUsage" :user-id="userId" />
    </div>
    <p class="text-xs leading-5 text-gray-500">{{ t('autoConfig.staticProxy.hint') }}</p>
    <div v-if="enabled" class="space-y-2">
      <p class="text-xs leading-5 text-gray-500">{{ t('autoConfig.staticProxy.todayHint') }}</p>
      <p v-if="failed" role="alert" class="text-sm text-red-600">{{ t('autoConfig.staticProxy.loadFailed') }} <button type="button" class="underline" @click="load">{{ t('autoConfig.retry') }}</button></p>
      <p v-if="loading">{{ t('common.loading') }}</p>
      <div class="max-h-48 space-y-2 overflow-y-auto rounded-xl border p-3 dark:border-dark-700">
        <table v-if="candidates.length" class="w-full text-left text-sm">
          <thead><tr class="text-xs text-gray-500"><th scope="col" class="pb-2">{{ t('autoConfig.staticProxy.proxy') }}</th><th scope="col" class="px-2 pb-2">{{ t('autoConfig.staticProxy.boundCount') }}</th><th scope="col" class="pb-2" :title="t('autoConfig.staticProxy.todayHint')">{{ t('autoConfig.staticProxy.todayCount') }}</th></tr></thead>
          <tbody><tr v-for="proxy in candidates" :key="proxy.id">
            <td class="py-1"><label class="flex items-center gap-2"><input :checked="ids.includes(proxy.id)" type="checkbox" :data-testid="'static-proxy-' + proxy.id" @change="toggle(proxy.id)" /><span>{{ proxy.name }} · #{{ proxy.id }}</span></label></td>
            <td class="px-2 tabular-nums">{{ proxy.account_count ?? 0 }}</td>
            <td class="tabular-nums" :data-testid="'oauth-usage-' + proxy.id">{{ proxy.oauth_usage_today ?? '—' }}</td>
          </tr></tbody>
        </table>
        <label v-for="id in unavailable" :key="id" class="flex items-center gap-2 text-sm text-amber-700"><input checked type="checkbox" @change="toggle(id)" />#{{ id }} · {{ t('autoConfig.staticProxy.unavailable') }}</label>
        <p v-if="!loading && !failed && !candidates.length" class="text-sm">{{ t('autoConfig.staticProxy.empty') }}</p>
      </div>
      <p v-if="!ids.length" role="alert" class="text-sm text-amber-700">{{ t('autoConfig.staticProxy.select') }}</p>
    </div>
  </fieldset>
</template>
<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getAllWithCount } from '@/api/admin/proxies'
import type { Proxy } from '@/types'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
const props = defineProps<{ enabled?: boolean; modelValue?: number[]; userId?: number }>()
const emit = defineEmits<{ 'update:enabled': [value: boolean]; 'update:modelValue': [value: number[]] }>()
const { t } = useI18n()
const proxies = ref<Proxy[]>([]), loading = ref(false), failed = ref(false)
let alive = true
const ids = computed(() => props.modelValue ?? [])
// The server validates public IP syntax and locks eligible rows at allocation.
const candidates = computed(() => proxies.value.filter(p => p.initial_static_eligible === true && p.status === 'active' && !p.mihomo_node_id && (!p.fallback_mode || p.fallback_mode === 'none') && !p.backup_proxy_id && (!p.expires_at || Date.parse(p.expires_at) > Date.now()) && ['http', 'https', 'socks5', 'socks5h'].includes(p.protocol)))
const unavailable = computed(() => ids.value.filter(id => !candidates.value.some(p => p.id === id)))
function toggle(id: number) { emit('update:modelValue', ids.value.includes(id) ? ids.value.filter(value => value !== id) : [...ids.value, id]) }
async function load() {
 loading.value = true; failed.value = false
 try { const result = await getAllWithCount(); if (alive) proxies.value = result }
 catch { if (alive) failed.value = true }
 finally { if (alive) loading.value = false }
}
watch(() => props.enabled, enabled => { if (enabled) void load() }, { immediate: true })
onBeforeUnmount(() => { alive = false })
</script>
