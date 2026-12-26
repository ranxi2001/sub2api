<template>
  <BaseDialog :show="true" :title="t(supplier ? 'supplierPortal.edit' : 'supplierPortal.create')" @close="close">
    <form class="space-y-4" @submit.prevent="save">
      <fieldset class="grid gap-4 sm:grid-cols-2" :disabled="busy || !!createdId">
        <label class="input-label">{{ t('supplierPortal.supplierName') }}
          <input v-model.trim="form.name" class="input mt-1" required maxlength="255" />
        </label>
        <label class="input-label">{{ t('supplierPortal.defaultRate') }}
          <span class="mt-1 flex gap-2">
            <input v-model.number="rate" type="number" min="0" step="any" class="input" />
            <button type="button" class="btn btn-secondary" :disabled="rate === ''" @click="rate = ''">{{ t('common.clear') }}</button>
          </span>
        </label>
        <label class="input-label">{{ t('supplierPortal.contact') }}
          <input v-model.trim="form.contact_name" class="input mt-1" maxlength="255" />
        </label>
        <label class="input-label">{{ t('supplierPortal.contactInfo') }}
          <input v-model.trim="form.contact_info" class="input mt-1" />
        </label>
        <label class="input-label sm:col-span-2">{{ t('supplierPortal.note') }}
          <textarea v-model.trim="form.settlement_note" class="input mt-1" rows="2" />
        </label>
        <label v-if="!supplier" class="flex items-center gap-2 text-sm">
          <input v-model="createLogin" type="checkbox" />{{ t('supplierPortal.createLogin') }}
        </label>
      </fieldset>
      <fieldset v-if="createLogin" class="grid gap-4 sm:grid-cols-2" :disabled="busy">
        <p v-if="createdId" role="status" class="text-sm text-amber-600 sm:col-span-2">{{ t('supplierPortal.loginPending') }}</p>
        <label class="input-label">{{ t('supplierPortal.email') }}
          <input v-model.trim="login.email" type="email" class="input mt-1" required />
        </label>
        <label class="input-label">{{ t('supplierPortal.password') }}
          <input v-model="login.password" type="password" autocomplete="new-password" class="input mt-1" minlength="8" maxlength="72" required />
        </label>
      </fieldset>
      <div class="flex justify-end gap-2">
        <button type="button" class="btn btn-secondary" :disabled="busy" @click="close">{{ t('common.cancel') }}</button>
        <button class="btn btn-primary" :disabled="busy || !form.name">{{ t('common.save') }}</button>
      </div>
    </form>
  </BaseDialog>
  <TotpStepUpDialog :controller="stepUp" />
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '@/api/client'
import type { Supplier } from '@/api/admin/suppliers'
import BaseDialog from '@/components/common/BaseDialog.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { useSupplierMutation } from './useSupplierMutation'

const { t } = useI18n()
const props = defineProps<{ supplier: Supplier | null }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const { stepUp, busy, run } = useSupplierMutation()
const form = reactive({
  name: props.supplier?.name ?? '', contact_name: props.supplier?.contact_name ?? '',
  contact_info: props.supplier?.contact_info ?? '', settlement_note: props.supplier?.settlement_note ?? ''
})
const rate = ref<number | ''>(props.supplier?.default_settlement_rate ?? '')
const createdId = ref<number>()
const createLogin = ref(false)
const login = reactive({ email: '', password: '' })

function close() {
  if (busy.value) return
  if (createdId.value) emit('saved')
  else emit('close')
}

async function save() {
  if (!form.name || busy.value) return
  const value = rate.value === '' ? null : rate.value
  const payload = {
    ...form,
    ...(value !== props.supplier?.default_settlement_rate ? { default_settlement_rate: value } : {})
  }
  const saved = await run(async () => {
    if (props.supplier) {
      await api.put(`/admin/suppliers/${props.supplier.id}`, payload)
      return
    }
    if (!createdId.value) createdId.value = (await api.post('/admin/suppliers', payload)).data.id
    if (createLogin.value) await api.post(`/admin/suppliers/${createdId.value}/login`, login)
  })
  if (saved) emit('saved')
}
</script>
