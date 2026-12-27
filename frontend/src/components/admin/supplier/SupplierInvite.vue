<template>
  <section class="card flex flex-wrap items-center gap-3 p-4">
    <label class="font-medium" for="supplier-invite">{{ t('supplierPortal.inviteLink') }}</label>
    <input id="supplier-invite" class="input min-w-48 flex-1 font-mono text-sm" :value="link" readonly @focus="selectLink" />
    <button v-if="failed" class="btn btn-secondary" @click="load">{{ t('common.retry') }}</button>
    <button class="btn btn-primary" :disabled="!link || busy" @click="copyToClipboard(link)">{{ t('common.copy') }}</button>
    <button class="btn btn-secondary" :disabled="!link || busy" @click="confirming = true">{{ t('common.reset') }}</button>
  </section>
  <ConfirmDialog :show="confirming" :title="t('supplierPortal.resetInvite')" :message="t('supplierPortal.resetWarning')"
    :confirm-text="t('common.reset')" danger @cancel="confirming = false" @confirm="regenerate" />
  <TotpStepUpDialog :controller="stepUp" />
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '@/api/client'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { useClipboard } from '@/composables/useClipboard'
import { useSupplierMutation } from './useSupplierMutation'

const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const { busy, stepUp, run } = useSupplierMutation()
const confirming = ref(false)
const failed = ref(false)
const link = ref('')

function selectLink(event: FocusEvent) {
  (event.target as HTMLInputElement).select()
}

async function load() {
  failed.value = false
  try {
    const { data } = await api.get('/admin/supplier-invite')
    link.value = window.location.origin + data.register_path
  } catch { failed.value = true }
}

async function regenerate() {
  confirming.value = false
  await run(async () => {
    const { data } = await api.post('/admin/supplier-invite/regenerate')
    link.value = window.location.origin + data.register_path
  })
}

onMounted(load)
</script>
