<template>
  <div class="inline-flex flex-wrap items-center gap-2">
    <button type="button" class="btn btn-secondary btn-sm" @click="openVersions">
      {{ t('admin.plugins.versions') }}
    </button>
    <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.pluginVersionRollback" :user-id="auth.user?.id" />
  </div>
  <BaseDialog
    :show="open"
    :title="t('admin.plugins.versionsTitle', { name: plugin.name })"
    :show-close-button="!rollingBack"
    :close-on-escape="!rollingBack"
    @close="closeVersions"
  >
    <p v-if="loading" role="status" class="text-sm text-gray-500">{{ t('common.loading') }}</p>
    <p v-else-if="loadError" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ loadError }}</p>
    <template v-else>
      <ul class="divide-y divide-gray-100 rounded-lg border border-gray-200 dark:divide-dark-700 dark:border-dark-600">
        <li v-for="version in versions" :key="version.id" class="flex flex-wrap items-center justify-between gap-3 p-3">
          <div>
            <p class="font-mono text-sm font-semibold text-gray-900 dark:text-white">{{ version.version }}</p>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ formatDateTime(version.installed_at) }} · {{ t(`admin.plugins.${version.signature_status}`) }}
            </p>
          </div>
          <span v-if="version.current" class="rounded bg-gray-100 px-2 py-1 text-xs dark:bg-dark-700">
            {{ t('admin.plugins.currentPackage') }}
          </span>
          <button
            v-else
            type="button"
            class="btn btn-secondary btn-sm"
            :disabled="!canRollback || rollingBack"
            @click="selected = version"
          >
            {{ t('admin.plugins.rollback') }}
          </button>
        </li>
      </ul>
      <p v-if="versions.length === 1" class="mt-3 text-sm text-gray-500 dark:text-gray-400">
        {{ t('admin.plugins.noVersionHistory') }}
      </p>
      <p v-else-if="pluginActive" class="mt-3 text-sm text-gray-500 dark:text-gray-400">
        {{ t('admin.plugins.rollbackRequiresDisabled') }}
      </p>
      <p v-else-if="selected" role="status" class="mt-3 rounded-lg bg-amber-50 p-3 text-sm text-amber-900 dark:bg-amber-900/20 dark:text-amber-200">
        {{ t('admin.plugins.confirmRollback', { version: selected.version }) }}
      </p>
    </template>
    <template v-if="selected" #footer>
      <button type="button" class="btn btn-secondary" :disabled="rollingBack" @click="selected = null">
        {{ t('common.cancel') }}
      </button>
      <button type="button" class="btn btn-primary" :disabled="!canRollback || rollingBack" @click="confirmRollback">
        {{ rollingBack ? t('common.processing') : t('admin.plugins.confirmRollbackAction') }}
      </button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI, type PluginInstallation } from '@/api/admin'
import type { PluginVersion } from '@/api/admin/plugins'
import BaseDialog from '@/components/common/BaseDialog.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import { formatDateTime } from '@/utils/format'

const props = defineProps<{
  plugin: Pick<PluginInstallation, 'id' | 'name' | 'state' | 'bindings'>
  busy: boolean
  rollback: (pluginId: number, versionId: number) => Promise<boolean>
}>()

const { t } = useI18n()
const auth = useAuthStore()
const open = ref(false)
const loading = ref(false)
const rollingBack = ref(false)
const loadError = ref('')
const versions = ref<PluginVersion[]>([])
const selected = ref<PluginVersion | null>(null)
const pluginActive = computed(() => props.plugin.state === 'enabled' || props.plugin.state === 'starting' ||
  props.plugin.bindings.some(binding => binding.enabled))
const canRollback = computed(() => !props.busy && !pluginActive.value)
let requestNumber = 0

async function openVersions(): Promise<void> {
  const request = ++requestNumber
  open.value = true
  loading.value = true
  loadError.value = ''
  selected.value = null
  try {
    const result = await adminAPI.plugins.listVersions(props.plugin.id)
    if (request === requestNumber) versions.value = result
  } catch {
    if (request === requestNumber) loadError.value = t('admin.plugins.versionLoadFailed')
  } finally {
    if (request === requestNumber) loading.value = false
  }
}

function closeVersions(): void {
  if (rollingBack.value) return
  requestNumber++
  open.value = false
  selected.value = null
}

async function confirmRollback(): Promise<void> {
  const version = selected.value
  if (!version || !canRollback.value || rollingBack.value) return
  rollingBack.value = true
  try {
    if (await props.rollback(props.plugin.id, version.id)) {
      open.value = false
      selected.value = null
    }
  } finally {
    rollingBack.value = false
  }
}
</script>
