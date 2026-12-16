<template>
  <div class="space-y-3">
    <label class="block text-sm">
      {{ t('common.password') }}
      <input ref="passwordEl" v-model="password" type="password" required :disabled="disabled"
        autocomplete="current-password" class="input mt-1 w-full" @input="invalid = false" />
    </label>
    <p v-if="invalid" role="alert" class="text-sm text-red-600">{{ t('teams.validation.passwordRequired') }}</p>
    <label v-if="factors?.totp_enabled !== false" class="block text-sm">
      {{ t('teams.verification.totpCode') }}
      <input v-model="code" inputmode="numeric" autocomplete="one-time-code" maxlength="6" pattern="[0-9]{6}"
        :disabled="disabled" class="input mt-1 w-full" />
    </label>
  </div>
</template>
<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ApiKeyVerificationFactors, ApiKeyVerificationPayload } from '@/api/teamKeyVerification'

defineProps<{ factors?: ApiKeyVerificationFactors | null; disabled?: boolean; purpose?: string }>()
const { t } = useI18n()
const password = ref('')
const passwordEl = ref<HTMLInputElement>()
const code = ref('')
const invalid = ref(false)

function buildVerification(): ApiKeyVerificationPayload | null {
  if (!password.value) {
    invalid.value = true
    passwordEl.value?.focus()
    return null
  }
  return { method: 'password', password: password.value, code: code.value || undefined }
}

function reset() {
  password.value = ''
  code.value = ''
  invalid.value = false
}
defineExpose({ buildVerification, reset })
</script>
