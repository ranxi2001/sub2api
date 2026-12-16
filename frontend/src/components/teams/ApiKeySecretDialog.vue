<template>
  <BaseDialog :show="show" :title="t('teams.keys.secretTitle')" @close="$emit('close')">
    <p class="mb-3">{{ t('teams.keys.secretHint') }}</p>
    <textarea readonly class="input w-full font-mono" :aria-label="t('teams.keys.secretTitle')" :value="secret" />
    <template #footer>
      <div class="flex flex-wrap justify-end gap-2">
        <button type="button" class="btn btn-secondary" @click="copyToClipboard(secret)">{{ t('common.copy') }}</button>
        <button type="button" class="btn btn-primary" @click="$emit('use')">{{ t('teams.keys.useAction') }}</button>
        <button type="button" class="btn btn-secondary" @click="$emit('close')">{{ t('teams.keys.detachedReceiptDone') }}</button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import BaseDialog from '@/components/common/BaseDialog.vue'
import { useI18n } from 'vue-i18n'
import { useClipboard } from '@/composables/useClipboard'
import type { ApiKey } from '@/types'

defineProps<{ show: boolean; secret: string; apiKey?: ApiKey | null; hideCcsImport?: boolean; canSeal?: boolean }>()
defineEmits<{ close: []; use: [] }>()
const { t } = useI18n()
const { copyToClipboard } = useClipboard()
</script>
