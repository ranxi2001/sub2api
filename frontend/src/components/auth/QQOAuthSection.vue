<template>
  <div class="space-y-4">
    <button type="button" :disabled="disabled" class="btn btn-secondary w-full" @click="startLogin">
      <svg class="icon mr-2 shrink-0" viewBox="0 0 24 24" width="20" height="20" aria-hidden="true">
        <path fill="#24272B" d="M12 1.5c-3.5 0-5.8 2.6-6 6.4-2.6 2.8-4 6.7-3 7.5.5.4 1.3-.1 2.2-1l.6 3.1c1 2.1 3.3 3.5 6.2 3.5s5.2-1.4 6.2-3.5l.6-3.1c.9.9 1.7 1.4 2.2 1 1-.8-.4-4.7-3-7.5-.2-3.8-2.5-6.4-6-6.4Z" />
        <path fill="#FFBE35" d="M7.8 18.4c-2.3.1-4.3 1.2-4.3 2.4 0 1.1 2.2 1.7 4.4 1.7 1.8 0 3.3-.5 4.1-1.2.8.7 2.3 1.2 4.1 1.2 2.2 0 4.4-.6 4.4-1.7 0-1.2-2-2.3-4.3-2.4Z" />
        <ellipse cx="12" cy="14.8" rx="5.4" ry="5.6" fill="white" />
        <path fill="#ED363C" d="M6.2 9.4c3.9 1.5 7.7 1.5 11.6 0l.8 2.6c-3.7 1.3-7.4 1.5-11.1.5l-.4 2.2-1.9-.5Z" />
        <ellipse cx="12" cy="8.4" rx="2.7" ry="1.1" fill="#FFBE35" />
        <ellipse cx="10.2" cy="5.8" rx=".9" ry="1.2" fill="white" />
        <ellipse cx="13.8" cy="5.8" rx=".9" ry="1.2" fill="white" />
      </svg>
      {{ t('auth.qq.signIn') }}
    </button>

    <div v-if="showDivider" class="flex items-center gap-3">
      <div class="h-px flex-1 bg-gray-200 dark:bg-dark-700"></div>
      <span class="text-xs text-gray-500 dark:text-dark-400">
        {{ t('auth.oauthOrContinue') }}
      </span>
      <div class="h-px flex-1 bg-gray-200 dark:bg-dark-700"></div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import type { OAuthLoginStart } from '@/api/auth'
import { resolveAffiliateReferralCode, storeOAuthAffiliateCode } from '@/utils/oauthAffiliate'

const props = withDefaults(defineProps<{
  disabled?: boolean
  affCode?: string
  showDivider?: boolean
}>(), {
  showDivider: true
})
const emit = defineEmits<{
  start: [request: OAuthLoginStart]
}>()

const route = useRoute()
const { t } = useI18n()

function startLogin(): void {
  const redirectTo = (route.query.redirect as string) || '/dashboard'
  storeOAuthAffiliateCode(resolveAffiliateReferralCode(props.affCode, route.query.aff, route.query.aff_code))
  emit('start', { provider: 'qq', params: { redirect: redirectTo } })
}
</script>
