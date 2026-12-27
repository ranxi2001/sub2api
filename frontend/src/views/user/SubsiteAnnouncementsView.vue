<template>
  <SubsitePage v-bind="page" section="announcements" :description="t('companySites.notice.hint')" @refresh="refresh">
    <section v-if="page.site" class="card">
      <div class="card-header flex flex-wrap items-center justify-between gap-3">
        <div class="min-w-0">
          <h2 class="break-words font-semibold text-highlighted">{{ audience }}</h2>
          <p class="mt-1 text-sm text-muted">{{ t(active ? 'companySites.notice.bell' : 'companySites.notice.inactive') }}</p>
        </div>
        <button v-if="active" class="btn btn-primary" :disabled="page.busy" @click="edit()">
          <Icon name="plus" size="sm" />{{ t('companySites.notice.create') }}
        </button>
      </div>
      <ul v-if="items.length" class="divide-y divide-gray-100 dark:divide-dark-700">
        <li v-for="item in items" :key="item.id" class="flex flex-wrap items-center justify-between gap-4 p-5">
          <div class="min-w-0 flex-1 basis-64">
            <div class="flex flex-wrap items-center gap-2">
              <span class="badge" :class="item.status === 'active' ? 'badge-success' : 'badge-gray'">
                {{ t(`companySites.notice.status.${item.status}`) }}
              </span>
              <h3 class="break-all font-medium text-highlighted">{{ item.title }}</h3>
            </div>
            <p class="mt-2 line-clamp-2 break-words text-sm text-muted">{{ item.content }}</p>
            <p class="mt-2 flex flex-wrap items-center gap-3 text-xs text-muted">
              <time :datetime="item.updated_at">{{ formatTeamDateTime(item.updated_at) }}</time>
              <span v-if="item.notify_mode === 'popup'">{{ t('companySites.notice.popup') }}</span>
              <span v-if="item.show_in_header">{{ t('companySites.notice.header') }}</span>
            </p>
          </div>
          <div class="flex flex-wrap gap-2">
            <button class="btn btn-secondary btn-sm" @click="preview = item">{{ t('companySites.notice.preview') }}</button>
            <template v-if="active">
              <button class="btn btn-secondary btn-sm" :disabled="page.busy" @click="edit(item)">{{ t('common.edit') }}</button>
              <button v-if="item.status === 'active'" class="btn btn-secondary btn-sm" :disabled="page.busy" @click="archive(item)">
                {{ t('companySites.notice.archive') }}
              </button>
              <button class="btn btn-secondary btn-sm text-error" :disabled="page.busy" @click="deleting = item">{{ t('common.delete') }}</button>
            </template>
          </div>
        </li>
      </ul>
      <EmptyState v-else :title="t('companySites.notice.empty')" />
      <div v-if="pages > 1" class="flex items-center justify-end gap-3 p-4">
        <button class="btn btn-secondary" :disabled="page.busy || current === 1" @click="changePage(current - 1)">{{ t('companySites.wallet.prev') }}</button>
        <span class="tabular-nums">{{ current }} / {{ pages }}</span>
        <button class="btn btn-secondary" :disabled="page.busy || current >= pages" @click="changePage(current + 1)">{{ t('companySites.wallet.next') }}</button>
      </div>
    </section>

    <BaseDialog :show="!!form" :title="t(editingId ? 'companySites.notice.edit' : 'companySites.notice.create')"
      :description="audience" @close="closeEditor">
      <form v-if="form" class="space-y-4" @submit.prevent="save('active')">
        <fieldset class="space-y-4" :disabled="page.busy">
          <label class="input-label">{{ t('companySites.notice.title') }}
            <input v-model="form.title" name="title" required maxlength="200" class="input mt-1" :placeholder="t('companySites.notice.titleExample')" />
            <span v-if="titleTooLong" class="input-error-text">{{ t('companySites.notice.titleLimit') }}</span>
          </label>
          <label class="input-label">{{ t('companySites.notice.content') }}
            <textarea v-model="form.content" name="content" required rows="6" maxlength="10000" class="input mt-1 h-auto resize-y"
              :placeholder="t('companySites.notice.contentExample')" />
          </label>
          <label class="flex items-center gap-2 text-sm">
            <input v-model="form.notify_mode" type="checkbox" true-value="popup" false-value="silent" />
            {{ t('companySites.notice.popup') }}
          </label>
          <label class="flex items-center gap-2 text-sm">
            <input v-model="form.show_in_header" type="checkbox" />
            {{ t('companySites.notice.header') }}
          </label>
        </fieldset>
        <div class="flex flex-wrap justify-end gap-2 pt-2">
          <button type="button" class="btn btn-secondary" :disabled="page.busy" @click="closeEditor">{{ t('common.cancel') }}</button>
          <button v-if="form.status !== 'active'" type="button" class="btn btn-secondary" :disabled="!canSave" @click="save('draft')">
            {{ t('companySites.notice.draft') }}
          </button>
          <button type="submit" class="btn btn-primary" :disabled="!canSave">
            {{ t(form.status === 'active' ? 'common.save' : 'companySites.notice.publish') }}
          </button>
        </div>
      </form>
    </BaseDialog>
    <ConfirmDialog :show="!!deleting" :title="t('common.delete')" :message="t('companySites.notice.confirmDelete', { title: deleting?.title })"
      danger @cancel="deleting = null" @confirm="remove" />
    <AnnouncementPopup v-if="preview" :announcement="preview" preview @close="preview = null" />
  </SubsitePage>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { subsitesAPI, type SubsiteAnnouncementInput } from '@/api/subsites'
import type { Announcement } from '@/types'
import AnnouncementPopup from '@/components/common/AnnouncementPopup.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import Icon from '@/components/icons/Icon.vue'
import SubsitePage from '@/components/user/subsite/SubsitePage.vue'
import { useSubsitePage } from '@/components/user/subsite/useSubsitePage'
import { extractTeamErrorMessage, formatTeamDateTime } from '@/utils/teamFormat'

const { t } = useI18n()
const items = ref<Announcement[]>([])
const current = ref(1)
const pages = ref(1)
const form = ref<SubsiteAnnouncementInput | null>(null)
const editingId = ref<number>()
const preview = ref<Announcement | null>(null)
const deleting = ref<Announcement | null>(null)
const { page, refresh, action } = useSubsitePage(async site => {
  if (site) await load(site.id, 1)
})
const active = computed(() => page.site?.status === 'active')
const audience = computed(() => t('companySites.notice.audience', { name: page.site?.site_name }))
const titleTooLong = computed(() => new TextEncoder().encode(form.value?.title.trim()).length > 200)
const canSave = computed(() => active.value && !page.busy && !titleTooLong.value && !!form.value?.title.trim() && !!form.value.content.trim())

async function load(id: number, number: number) {
  const result = await subsitesAPI.announcements(id, number)
  items.value = result.items
  current.value = result.page
  pages.value = result.pages
}

function changePage(number: number) {
  action(id => load(id, number), false)
}

function fields(item: Announcement): SubsiteAnnouncementInput {
  const { title, content, status, notify_mode, show_in_header = false } = item
  return { title, content, status, notify_mode, show_in_header }
}

function edit(item?: Announcement) {
  editingId.value = item?.id
  form.value = item ? fields(item) : { title: '', content: '', status: 'draft', notify_mode: 'silent', show_in_header: false }
}

function closeEditor() {
  if (!page.busy) form.value = null
}

function mutate(task: (id: number) => Promise<unknown>, number = current.value) {
  if (!active.value) return
  action(async id => {
    await task(id)
    form.value = null
    deleting.value = null
    // A failed list refresh must not invite the owner to submit the same notice twice.
    try {
      await load(id, number)
    } catch (error) {
      page.error = extractTeamErrorMessage(error, t('common.error'))
    }
  })
}

function save(status: 'active' | 'draft') {
  if (!form.value || !canSave.value) return
  const data = { ...form.value, title: form.value.title.trim(), content: form.value.content.trim(), status }
  const announcementId = editingId.value
  if (announcementId) {
    mutate(id => subsitesAPI.updateAnnouncement(id, announcementId, data))
  } else {
    mutate(id => subsitesAPI.createAnnouncement(id, data), 1)
  }
}

function archive(item: Announcement) {
  mutate(id => subsitesAPI.updateAnnouncement(id, item.id, { ...fields(item), status: 'archived' }))
}

function remove() {
  const item = deleting.value
  if (!item) return
  const nextPage = items.value.length === 1 ? Math.max(1, current.value - 1) : current.value
  mutate(id => subsitesAPI.deleteAnnouncement(id, item.id), nextPage)
}
</script>
