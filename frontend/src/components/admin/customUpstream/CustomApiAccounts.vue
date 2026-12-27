<template>
  <BaseDialog show :title="t('customUpstream.accounts.title', { name: api.name })" width="wide" @close="emit('close')">
    <div class="space-y-4 text-sm">
      <p class="text-gray-600 dark:text-dark-200">{{ e('hint') }}</p>
      <AccountSearch :placeholder="e('add')" platform="openai" type="apikey" :exclude="serving.map(account => account.id)" @choose="account => { pending = account; error = '' }" />
      <div v-if="pending" class="flex flex-wrap items-center gap-2 rounded-xl bg-primary-50 px-4 py-3 dark:bg-primary-500/10" data-testid="account-pending">
        <span class="mr-auto">{{ t('customUpstream.accounts.ask', { name: pending.name }) }}</span>
        <button type="button" class="btn btn-primary btn-sm" :disabled="busy" data-testid="account-only" @click="change(pending.id, true, true)">{{ e('onlyThis') }}</button>
        <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" data-testid="account-both" @click="change(pending.id, true, false)">{{ e('both') }}</button>
      </div>
      <p v-if="error" role="alert" class="text-red-600 dark:text-red-300" data-testid="accounts-error">{{ error }}</p>
      <p v-if="!serving.length" class="rounded-xl border border-dashed border-gray-200 px-4 py-6 text-center text-gray-500 dark:border-dark-700 dark:text-dark-300">{{ e('empty') }}</p>
      <ul v-else class="divide-y divide-gray-100 rounded-xl border border-gray-200 dark:divide-dark-700 dark:border-dark-700">
        <li v-for="account in serving" :key="account.id" class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3" :data-testid="'serving-' + account.id">
          <div class="min-w-0 flex-1 basis-48">
            <p class="truncate font-medium">{{ account.name }} <span v-if="account.status !== 'active'" class="ml-1 text-xs font-normal text-amber-700 dark:text-amber-300">{{ e('inactive') }}</span></p>
            <p class="truncate text-xs text-gray-500 dark:text-dark-300">{{ account.base_url }}</p>
          </div>
          <label class="flex items-center gap-2 text-xs">
            <input type="checkbox" :checked="!account.only" :disabled="busy" data-testid="serves-ordinary" @change="change(account.id, true, !account.only)" />{{ e('ordinary') }}
          </label>
          <button type="button" class="text-xs font-medium text-red-600 hover:underline disabled:opacity-50 dark:text-red-300" :disabled="busy" data-testid="account-remove" @click="change(account.id, false, false)">{{ e('remove') }}</button>
        </li>
      </ul>
    </div>
    <template #footer><button type="button" class="btn btn-primary" @click="emit('close')">{{ t('customUpstream.accounts.done') }}</button></template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { customUpstreamAPI, type CustomApi, type CustomApiAccount } from '@/api/admin/customUpstream'
import BaseDialog from '@/components/common/BaseDialog.vue'
import AccountSearch, { type FoundAccount } from './AccountSearch.vue'
import { upstreamErrorText } from './customApiText'

const accounts = defineModel<CustomApiAccount[]>({ required: true })
const props = defineProps<{ api: CustomApi }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const e = (key: string) => t('customUpstream.accounts.' + key)
const serving = computed(() => accounts.value.filter(account => account.apis.includes(props.api.id)))
const busy = ref(false)
const error = ref('')

// A vendor's account cannot answer ordinary requests, and one that already
// answers them must not stop. Only the administrator knows which it is.
const pending = ref<FoundAccount>()

async function change(id: number, enabled: boolean, only: boolean) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const changed = await customUpstreamAPI.changeAccount({ api: props.api.id, account_id: id, enabled, only })
    const others = accounts.value.filter(account => account.id !== id)
    accounts.value = (changed.apis.length ? [...others, changed] : others).sort((a, b) => a.id - b.id)
    pending.value = undefined
  } catch (problem) {
    error.value = upstreamErrorText(problem, t)
    accounts.value = [...accounts.value]
  } finally {
    busy.value = false
  }
}
</script>
