<template>
  <SubsitePage v-bind="page" section="groups" :description="t('companySites.pricingDescription')" @refresh="refresh">
    <section class="card space-y-4 p-6">
      <div class="flex flex-wrap items-start justify-between gap-5">
        <div class="max-w-xl">
          <h2 class="font-semibold text-highlighted">{{ t('companySites.globalMarkup') }}</h2>
          <p class="stat-value mt-1 tabular-nums">{{ savedMarkup }}%</p>
          <p class="mt-2 text-sm text-muted">{{ t('companySites.markupHint') }}</p>
          <p class="mt-1 text-sm text-muted">{{ t('companySites.pricingHint') }}</p>
        </div>
        <form class="flex flex-wrap items-start gap-3" @submit.prevent="saveMarkup">
          <MarkupInput v-model="markup" :label="t('companySites.globalMarkup')" :disabled="locked" />
          <button class="btn btn-primary" :disabled="locked || !validPercent(markup)">{{ t('common.save') }}</button>
        </form>
      </div>
      <p v-if="page.site?.status !== 'active'" class="rounded-lg bg-elevated p-3 text-sm text-muted">{{ t('companySites.inactiveHint') }}</p>
    </section>
    <section class="card overflow-hidden">
      <div class="card-header flex flex-wrap items-center gap-3">
        <h2 class="font-semibold text-highlighted">{{ t('companySites.authorizedGroups') }}</h2>
        <span v-if="!groupsError" class="badge badge-primary tabular-nums">{{ groups.length }}</span>
      </div>
      <div v-if="groupsError" role="alert" class="card-body flex flex-wrap items-center justify-between gap-3">
        <p class="text-sm text-error">{{ t('companySites.groupsError') }} · {{ groupsError }}</p>
        <button class="btn btn-secondary" :disabled="page.busy" @click="action(loadGroups, false)">{{ t('common.retry') }}</button>
      </div>
      <EmptyState v-else-if="!groups.length" :title="t('companySites.noGroups')" :description="t('companySites.noGroupsHint')" />
      <div v-else class="overflow-x-auto">
        <table class="table whitespace-nowrap">
          <thead>
            <tr>
              <th>{{ t('companySites.group') }}</th>
              <th>{{ t('common.status') }}</th>
              <th class="!text-right">{{ t('companySites.floor') }}</th>
              <th class="!text-right">{{ t('companySites.effectiveSale') }}</th>
              <th>{{ t('companySites.groupMarkup') }}</th>
              <th class="!text-right">{{ t('common.actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="group in groups" :key="group.group_id">
              <td>
                <label class="text-xs text-muted" :for="`subsite-display-name-${group.group_id}`">{{ t('companySites.displayName') }}</label>
                <div class="mt-1 flex items-center gap-2">
                  <input :id="`subsite-display-name-${group.group_id}`" v-model="displayNames[group.group_id]" :disabled="locked" maxlength="100" class="input min-w-0" :placeholder="group.group_name" />
                  <button type="button" class="btn btn-secondary" :disabled="locked || displayNames[group.group_id] === group.display_name" @click="saveDisplayName(group.group_id)">{{ t('common.save') }}</button>
                </div>
                <p class="font-medium text-highlighted">{{ group.display_name || group.group_name }}</p>
                <p v-if="group.display_name && group.display_name !== group.group_name" class="text-xs text-muted">{{ group.group_name }}</p>
              </td>
              <td><span class="badge badge-success">{{ t('companySites.enabled') }}</span></td>
              <td class="text-right font-mono tabular-nums">{{ group.floor }}×</td>
              <td class="text-right font-mono font-semibold tabular-nums">{{ group.effective_sell_multiplier }}×</td>
              <td>
                <span v-if="group.markup_override != null" class="badge badge-primary tabular-nums">
                  {{ t('companySites.override') }} · {{ toPercent(group.markup_override) }}%
                </span>
                <span v-else-if="group.sell_multiplier != null" class="badge badge-primary">{{ t('companySites.fixedPrice') }}</span>
                <span v-else class="badge badge-gray">{{ t('companySites.inherited') }}</span>
              </td>
              <td>
                <form v-if="editing === group.group_id" class="flex items-start justify-end gap-2" @submit.prevent="saveOverride(group.group_id)">
                  <MarkupInput v-model="override" :label="`${group.group_name} · ${t('companySites.groupMarkup')}`" :disabled="locked" />
                  <button class="btn btn-primary" :disabled="locked || !validPercent(override)">{{ t('common.save') }}</button>
                  <button type="button" class="btn btn-secondary" :disabled="locked" @click="editing = null">{{ t('common.cancel') }}</button>
                </form>
                <div v-else class="flex justify-end gap-2">
                  <button class="btn btn-secondary" :disabled="locked" @click="edit(group)">{{ t('companySites.editMarkup') }}</button>
                  <button v-if="group.markup_override != null || group.sell_multiplier != null" class="btn btn-secondary"
                    :disabled="locked" @click="reset(group.group_id)">{{ t('companySites.restoreGlobal') }}</button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </SubsitePage>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { subsitesAPI, type SubsiteOwnerGroup } from '@/api/subsites'
import EmptyState from '@/components/common/EmptyState.vue'
import MarkupInput from '@/components/user/subsite/MarkupInput.vue'
import SubsitePage from '@/components/user/subsite/SubsitePage.vue'
import { useSubsitePage } from '@/components/user/subsite/useSubsitePage'
import { validPercent } from '@/components/user/subsite/validation'
import { extractTeamErrorMessage } from '@/utils/teamFormat'

const { t } = useI18n()
const groups = ref<SubsiteOwnerGroup[]>([])
const displayNames = ref<Record<number, string>>({})
const groupsError = ref('')
const markup = ref<number | ''>('')
const savedMarkup = ref(0)
const editing = ref<number | null>(null)
const override = ref<number | ''>('')
const { page, refresh, action } = useSubsitePage(async site => {
  if (!site) return
  const [result] = await Promise.all([subsitesAPI.markup(site.id), loadGroups(site.id)])
  markup.value = savedMarkup.value = toPercent(result.markup_rate)
})
const locked = computed(() => page.busy || page.site?.status !== 'active')

async function loadGroups(id: number) {
  editing.value = null
  try {
    groups.value = await subsitesAPI.groups(id)
    displayNames.value = Object.fromEntries(groups.value.map(group => [group.group_id, group.display_name || '']))
    groupsError.value = ''
  } catch (error) {
    groupsError.value = extractTeamErrorMessage(error, t('common.error'))
  }
}

function saveDisplayName(groupId: number) {
  if (locked.value || !page.site) return
  const siteId = page.site.id
  const displayName = displayNames.value[groupId] || ''
  action(async () => {
    await subsitesAPI.saveDisplayName(siteId, groupId, displayName)
    await loadGroups(siteId)
  })
}

function toPercent(rate: number) {
  return Number((rate * 100).toFixed(4))
}

function saveMarkup() {
  const percent = markup.value
  if (locked.value || !validPercent(percent)) return
  action(async id => {
    await subsitesAPI.saveMarkup(id, Number((percent / 100).toFixed(6)))
    savedMarkup.value = percent
    await loadGroups(id)
  })
}

function edit(group: SubsiteOwnerGroup) {
  editing.value = group.group_id
  override.value = group.markup_override == null ? savedMarkup.value : toPercent(group.markup_override)
}

function saveOverride(groupId: number) {
  const percent = override.value
  if (locked.value || !validPercent(percent)) return
  action(async id => {
    await subsitesAPI.saveOverride(id, groupId, Number((percent / 100).toFixed(6)))
    await loadGroups(id)
  })
}

function reset(groupId: number) {
  action(async id => {
    await subsitesAPI.clearOverride(id, groupId)
    await loadGroups(id)
  })
}
</script>
