<template>
  <section
    id="qqbot-settings-panel-tickets"
    role="tabpanel"
    aria-labelledby="qqbot-settings-tab-tickets"
    class="card space-y-5 p-6"
  >
    <h2 class="text-lg font-semibold">{{ t('qqbot.tickets.title') }}</h2>
    <fieldset :disabled="busy" class="grid gap-4 sm:grid-cols-2">
      <label v-for="key in switches" :key="key" class="flex items-center gap-3">
        <input
          type="checkbox"
          :checked="model[key]"
          :disabled="key === 'recall' && !model.sensitive"
          @change="toggle(key)"
        />
        {{ t(`qqbot.tickets.${key}`) }}
      </label>
    </fieldset>
    <p class="text-sm text-gray-500">{{ t('qqbot.tickets.hint') }}</p>
    <div class="flex items-center justify-between border-t pt-4 dark:border-dark-700">
      <h3 class="font-medium">{{ t('qqbot.tickets.rules') }}</h3>
      <button type="button" class="btn btn-secondary" :disabled="loading" @click="reload">
        {{ t('qqbot.tickets.reload') }}
      </button>
    </div>
    <dl v-if="limits" class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
      <div v-for="key in fields" :key="key">
        <dt class="text-sm text-gray-500">{{ t(`qqbot.tickets.${key}`) }}</dt>
        <dd class="text-lg font-semibold">{{ limits[key] }}</dd>
      </div>
    </dl>
    <p v-else role="status">
      {{ t(loading ? 'qqbot.tickets.loading' : 'qqbot.tickets.error') }}
    </p>
  </section>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getSettings } from '@/api/admin/settings'
import type { QQBotConfig } from '@/api/qqbot'
import type { SupportTicketConfig } from '@/api/supportTickets'

const { t } = useI18n()
defineProps<{ busy: boolean }>()
const model = defineModel<QQBotConfig['tickets']>({ required: true })
const switches = [
  'enabled', 'create', 'reply', 'list',
  'recall_created', 'guide', 'sensitive', 'recall'
] as const
const fields = [
  'min_total_recharge', 'min_account_age_days', 'max_open_per_user', 'daily'
] as const
const limits = ref<SupportTicketConfig & { daily: number }>()
const loading = ref(false)

function toggle(key: typeof switches[number]) {
  const next = { ...model.value, [key]: !model.value[key] }
  if (!next.sensitive) next.recall = false
  model.value = next
}

async function reload() {
  loading.value = true
  try {
    const settings = await getSettings()
    // SupportTicketTicketsPerDay is a fixed service limit.
    limits.value = { ...settings.support_ticket_config, daily: 10 }
  } catch {
    limits.value = undefined
  } finally {
    loading.value = false
  }
}

onMounted(reload)
</script>
