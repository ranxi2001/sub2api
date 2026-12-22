<template>
  <AppLayout>
    <TablePageLayout>
      <template #filters>
        <div class="flex flex-wrap items-center gap-3">
          <div class="flex-1 sm:max-w-72">
            <input
              v-model="keyword"
              type="search"
              class="input"
              :placeholder="t('supportTickets.filters.keywordPlaceholder')"
              :aria-label="t('supportTickets.filters.keywordPlaceholder')"
              data-testid="ticket-keyword"
              @input="onKeyword"
            />
          </div>
          <Select v-model="status" :options="statusOptions" class="w-36" data-testid="ticket-status-filter" />
          <Select v-model="sort" :options="sortOptions" class="w-36" data-testid="ticket-sort" />
          <Select
            v-if="categories.length"
            v-model="category"
            :options="categoryOptions"
            class="w-44"
            data-testid="ticket-category-filter"
          />
          <div class="flex flex-1 justify-end">
            <button type="button" class="btn btn-secondary" :disabled="loading" :title="t('supportTickets.refresh')" :aria-label="t('supportTickets.refresh')" @click="load">
              <Icon name="refresh" size="md" :class="loading ? 'animate-spin' : ''" />
            </button>
          </div>
        </div>
      </template>

      <template #table>
        <DataTable :columns="columns" :data="tickets" :loading="loading" row-key="id" clickable-rows @row-click="openTicket">
          <template #cell-title="{ row }">
            <div class="min-w-0 max-w-md">
              <div class="flex items-center gap-2">
                <span
                  v-if="row.admin_unread"
                  class="h-2 w-2 shrink-0 rounded-full bg-red-500"
                  :title="t('supportTickets.newFromUser')"
                  data-testid="ticket-unread"
                ></span>
                <router-link
                  :to="`/admin/support-tickets/${row.id}`"
                  class="truncate font-medium text-gray-900 hover:text-primary-600 dark:text-white dark:hover:text-primary-400"
                  @click.stop
                >{{ row.title }}</router-link>
              </div>
              <div class="mt-1 flex items-center gap-2 text-xs text-gray-500 dark:text-dark-400">
                <span>#{{ row.id }}</span>
                <span>{{ row.category || t('supportTickets.noCategory') }}</span>
              </div>
            </div>
          </template>
          <template #cell-user="{ row }">
            <span class="text-sm" :class="row.user?.deleted ? 'text-gray-400 line-through' : 'text-gray-700 dark:text-gray-300'">
              {{ row.user?.email || `#${row.user_id}` }}
              <span
                v-if="row.user?.support_ticket_banned"
                class="ml-1 rounded bg-red-100 px-1 py-0.5 text-[10px] font-medium text-red-700 dark:bg-red-900/40 dark:text-red-300"
              >{{ t('supportTickets.admin.ticketAccessBanned') }}</span>
            </span>
          </template>
          <template #cell-status="{ row }">
            <TicketStatusBadge :status="row.status" />
          </template>
          <template #cell-urgency="{ row }">
            <span
              v-if="row.ai_review?.status === 'success' && row.ai_review.urgency_score != null"
              class="inline-flex items-center rounded-md px-1.5 py-0.5 text-xs font-medium ring-1 ring-inset"
              :class="urgencyClasses(row.ai_review.urgency_score)"
              :title="row.ai_review.summary"
              data-testid="ticket-urgency"
            >
              {{ row.ai_review.urgency_score }}
            </span>
            <span v-else-if="row.ai_review?.status === 'pending'" class="text-xs text-gray-400" data-testid="ticket-urgency-pending">
              {{ t('supportTickets.aiReview.shortPending') }}
            </span>
            <span v-else class="text-xs text-gray-300 dark:text-gray-600">—</span>
          </template>
          <template #cell-last_message_at="{ row }">
            <div class="text-sm text-gray-700 dark:text-gray-300">{{ formatRelativeTime(row.last_message_at) }}</div>
            <div class="text-xs text-gray-500 dark:text-dark-400">
              {{ row.last_message_role === 'user' ? t('supportTickets.admin.lastFromUser') : t('supportTickets.admin.lastFromAdmin') }}
            </div>
          </template>
          <template #empty>
            <EmptyState :title="t('supportTickets.adminEmpty')" />
          </template>
        </DataTable>
      </template>

      <template #pagination>
        <Pagination
          v-if="total > 0"
          :page="page"
          :total="total"
          :page-size="pageSize"
          @update:page="changePage"
          @update:page-size="changePageSize"
        />
      </template>
    </TablePageLayout>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import DataTable from '@/components/common/DataTable.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import Pagination from '@/components/common/Pagination.vue'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'
import type { Column } from '@/components/common/types'
import TicketStatusBadge from '@/features/support-tickets/TicketStatusBadge.vue'
import { supportTicketErrorMessage } from '@/features/support-tickets/supportTickets'
import { getAdminSummary, listTickets, type SupportTicket, type SupportTicketStatusFilter } from '@/api/supportTickets'
import { useAppStore } from '@/stores/app'
import { useSupportTicketStore } from '@/stores/supportTickets'
import { formatRelativeTime } from '@/utils/format'

const { t } = useI18n()
const router = useRouter()
const appStore = useAppStore()
const ticketStore = useSupportTicketStore()

const tickets = ref<SupportTicket[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const status = ref<SupportTicketStatusFilter>('open')
const sort = ref<'' | 'urgency'>('')
const category = ref('')
const keyword = ref('')
const categories = ref<string[]>([])
const loading = ref(false)
let keywordTimer: ReturnType<typeof setTimeout> | undefined

const columns = computed<Column[]>(() => [
  { key: 'title', label: t('supportTickets.columns.ticket') },
  { key: 'user', label: t('supportTickets.columns.user') },
  { key: 'status', label: t('supportTickets.columns.status') },
  { key: 'urgency', label: t('supportTickets.aiReview.scores.urgency') },
  { key: 'message_count', label: t('supportTickets.columns.messages') },
  { key: 'last_message_at', label: t('supportTickets.columns.updated') },
])

const sortOptions = computed(() => [
  { value: '', label: t('supportTickets.filters.sortDefault') },
  { value: 'urgency', label: t('supportTickets.filters.sortUrgency') },
])

function urgencyClasses(score: number): string {
  if (score >= 70) return 'bg-red-50 text-red-700 ring-red-600/20 dark:bg-red-900/30 dark:text-red-300 dark:ring-red-400/20'
  if (score >= 40) return 'bg-amber-50 text-amber-700 ring-amber-600/20 dark:bg-amber-900/30 dark:text-amber-300 dark:ring-amber-400/20'
  return 'bg-gray-100 text-gray-600 ring-gray-500/20 dark:bg-dark-700 dark:text-gray-300 dark:ring-white/10'
}

const statusOptions = computed(() => [
  { value: 'open', label: t('supportTickets.filters.open') },
  { value: 'pending', label: t('supportTickets.status.pending') },
  { value: 'processing', label: t('supportTickets.status.processing') },
  { value: 'replied', label: t('supportTickets.status.replied') },
  { value: 'closed', label: t('supportTickets.status.closed') },
  { value: '', label: t('supportTickets.filters.all') },
])

const categoryOptions = computed(() => [
  { value: '', label: t('supportTickets.filters.allCategories') },
  ...categories.value.map((name) => ({ value: name, label: name })),
])

async function load() {
  loading.value = true
  try {
    const [list, summary] = await Promise.all([
      listTickets({
        status: status.value,
        category: category.value || undefined,
        keyword: keyword.value.trim() || undefined,
        sort: sort.value || undefined,
        page: page.value,
        page_size: pageSize.value,
      }),
      getAdminSummary(),
    ])
    tickets.value = list.items
    total.value = list.total
    categories.value = summary.categories
    ticketStore.setAdminPending(summary.pending_count)
  } catch (err) {
    appStore.showError(supportTicketErrorMessage(err, t, 'supportTickets.loadFailed'))
  } finally {
    loading.value = false
  }
}

function reload() {
  page.value = 1
  load()
}

function onKeyword() {
  if (keywordTimer) clearTimeout(keywordTimer)
  keywordTimer = setTimeout(reload, 300)
}

function changePage(value: number) {
  page.value = value
  load()
}

function changePageSize(value: number) {
  pageSize.value = value
  reload()
}

function openTicket(row: SupportTicket) {
  router.push(`/admin/support-tickets/${row.id}`)
}

watch([status, category, sort], reload)
onMounted(load)
onBeforeUnmount(() => {
  if (keywordTimer) clearTimeout(keywordTimer)
})
</script>
