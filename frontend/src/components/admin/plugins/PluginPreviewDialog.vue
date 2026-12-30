<template>
  <BaseDialog :show="preview !== null" :title="t('admin.plugins.previewTitle')" width="wide" @close="$emit('close')">
    <div v-if="preview" class="space-y-4 text-sm text-gray-700 dark:text-gray-200">
      <p>{{ t('admin.plugins.previewNotice') }}</p>
      <dl class="grid grid-cols-1 gap-2 sm:grid-cols-[auto_1fr]">
        <dt>{{ t('admin.plugins.previewIdentity') }}</dt><dd class="break-all font-mono">{{ preview.manifest.id }} · {{ preview.manifest.version }}</dd>
        <dt>{{ t('admin.plugins.previewName') }}</dt><dd>{{ preview.manifest.name }} · {{ preview.manifest.author || '-' }}</dd>
        <dt>{{ t('admin.plugins.previewDescription') }}</dt><dd>{{ preview.manifest.description || '-' }}</dd>
        <dt>{{ t('admin.plugins.previewReplacement') }}</dt><dd>{{ preview.existing_version || t('admin.plugins.previewNew') }} <strong v-if="preview.conflict" class="text-red-600">{{ t('admin.plugins.previewConflict') }}</strong></dd>
        <dt>{{ t('admin.plugins.previewCompatibility') }}</dt><dd>{{ preview.compatibility.status }} · {{ preview.compatibility.message }} ({{ preview.compatibility.current_sub2api_version }} / {{ preview.compatibility.required_sub2api_version }})</dd>
        <dt>{{ t('admin.plugins.previewCapabilities') }}</dt><dd><span v-for="capability in preview.manifest.capabilities" :key="capability.id" class="block break-all">{{ capability.id }} · {{ capability.platform }} · {{ capability.account_type }}</span></dd>
        <dt>{{ t('admin.plugins.signature') }}</dt><dd>{{ preview.signature_status }} · {{ preview.publisher_key_id || t('admin.plugins.previewNoSigner') }}</dd>
        <dt>SHA-256</dt><dd class="break-all font-mono">{{ preview.artifact_sha256 }}</dd>
      </dl>
      <p>{{ t('admin.plugins.previewPermissions') }}</p>
    </div>
    <template #footer>
      <button type="button" class="btn btn-secondary" :disabled="busy" @click="$emit('close')">{{ t('common.cancel') }}</button>
      <button type="button" class="btn btn-primary" :disabled="busy || !preview || preview.conflict" @click="$emit('confirm')">{{ t('admin.plugins.previewConfirm') }}</button>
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
</script>
