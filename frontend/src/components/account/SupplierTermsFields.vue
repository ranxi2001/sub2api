<template>
  <fieldset class="space-y-2">
    <label class="input-label">{{ t('supplierPortal.declaredRate') }}
      <input v-model.number="terms.declared_rate" type="number" required min="0" step="any" class="input" />
    </label>
    <label v-for="(key, field) in policies" :key="field" class="flex items-center gap-2">
      <input v-model="terms[field]" type="checkbox" />{{ t(`supplierPortal.${key}`) }}
    </label>
  </fieldset>
</template>
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { SupplyTerms } from '@/api/supplierAccounts'
const terms = defineModel<SupplyTerms>({ required: true })
const { t } = useI18n()
const policies = {
  supply_allow_distillation_group: 'allowDistillation',
  supply_forbid_distillation: 'forbidDistillation',
  supply_forbid_coding_annotation: 'forbidCoding'
} as const
</script>
