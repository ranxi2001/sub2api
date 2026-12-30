<template>
  <BaseDialog :show="preview !== null" :title="p('previewTitle')" width="wide" @close="$emit('close')">
    <div v-if="preview" class="space-y-5 break-words text-sm text-gray-700 dark:text-gray-200">
      <header class="flex flex-wrap items-start justify-between gap-3">
        <div class="min-w-0 space-y-1">
          <h3 class="text-lg font-semibold text-gray-950 dark:text-white">{{ preview.manifest.name }}</h3>
          <p class="text-xs text-gray-500 dark:text-dark-300">
            <code>{{ preview.manifest.id }}</code>
            <span v-if="preview.manifest.author"> · {{ preview.manifest.author }}</span>
          </p>
          <p v-if="preview.manifest.description">{{ preview.manifest.description }}</p>
        </div>
        <div class="flex max-w-full flex-wrap items-center gap-2 rounded-lg bg-gray-50 px-3 py-2 text-sm dark:bg-dark-700">
          <span v-if="preview.existing_version" class="text-gray-500 dark:text-dark-200">
            <span class="sr-only">{{ p('previewReplacement') }}</span>
            v{{ preview.existing_version }} →
          </span>
          <span v-else class="text-xs">{{ p('previewNew') }}</span>
          <strong class="font-mono text-primary-700 dark:text-primary-300">v{{ preview.manifest.version }}</strong>
        </div>
      </header>
      <p v-if="preview.conflict" role="alert" class="rounded-lg bg-red-50 p-3 font-medium text-red-700 dark:bg-red-950 dark:text-red-200">{{ p('previewConflict') }}</p>
      <div class="grid gap-3 sm:grid-cols-2">
        <section class="space-y-2 rounded-xl border border-gray-200 p-4 dark:border-dark-600">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h4 class="font-medium">{{ p('compatibility') }}</h4>
            <span :class="badge(preview.compatibility.status === 'compatible')">{{ p(preview.compatibility.status) }}</span>
          </div>
          <p class="text-xs">{{ p('currentVersion') }} · {{ preview.compatibility.current_sub2api_version }}</p>
          <p class="text-xs">{{ p('requiredVersion') }} · {{ preview.compatibility.required_sub2api_version }}</p>
          <p v-if="!preview.compatibility.tested" class="text-xs">{{ preview.compatibility.message }}</p>
        </section>
        <section class="space-y-2 rounded-xl border border-gray-200 p-4 dark:border-dark-600">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h4 class="font-medium">{{ p('signature') }}</h4>
            <span :class="badge(preview.signature_status === 'trusted')">{{ p(preview.signature_status) }}</span>
          </div>
          <p class="break-all text-xs">{{ preview.publisher_key_id || p('previewNoSigner') }}</p>
          <p class="break-all font-mono text-xs text-gray-500 dark:text-dark-300">SHA-256 · {{ preview.artifact_sha256 }}</p>
        </section>
      </div>
      <section class="space-y-2">
        <h4 class="font-medium">{{ p('previewCapabilities') }}</h4>
        <div v-for="capability in preview.manifest.capabilities" :key="capability.id" class="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-gray-50 px-3 py-2 text-xs dark:bg-dark-700">
          <code class="break-all">{{ capability.id }}</code>
          <span>{{ capability.platform }} · {{ capability.account_type }}</span>
        </div>
        <p class="text-xs leading-5 text-gray-500 dark:text-dark-300">{{ p('previewPermissions') }} {{ p('previewNotice') }}</p>
      </section>
    </div>
    <template #footer>
      <button type="button" class="btn btn-secondary" :disabled="busy" @click="$emit('close')">{{ t('common.cancel') }}</button>
      <button type="button" class="btn btn-primary" :disabled="busy || !preview || preview.conflict" @click="$emit('confirm')">{{ p('previewConfirm') }}</button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import type { PluginPreview } from '@/api/admin/plugins'
defineProps<{ preview: PluginPreview | null; busy: boolean }>()
defineEmits<{ close: []; confirm: [] }>()
const { t } = useI18n()
const p = (key: string) => t('admin.plugins.' + key)
const badge = (ok: boolean) => [
  'rounded-full px-2 py-0.5 text-xs font-medium',
  ok
    ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950 dark:text-emerald-200'
    : 'bg-amber-50 text-amber-800 dark:bg-amber-950 dark:text-amber-200'
]
</script>
