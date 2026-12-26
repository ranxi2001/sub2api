<template>
  <div class="w-44">
    <div class="relative">
      <input v-model="percent" type="number" inputmode="decimal" required min="0" max="99999999.9999" step="0.0001"
        class="input pr-8 text-right tabular-nums" :aria-label="label" :aria-invalid="invalid" :disabled="disabled" />
      <span class="pointer-events-none absolute inset-y-0 right-3 flex items-center text-muted">%</span>
    </div>
    <p v-if="invalid" class="input-error-text whitespace-normal" aria-live="polite">{{ t('companySites.invalidMarkup') }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { validPercent } from './validation'

defineProps<{ label: string; disabled: boolean }>()
const percent = defineModel<number | ''>({ required: true })
const { t } = useI18n()
const invalid = computed(() => !validPercent(percent.value))
</script>
