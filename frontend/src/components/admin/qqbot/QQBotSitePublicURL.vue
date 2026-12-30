<template>
  <div class="space-y-1">
    <div class="flex items-center gap-2">
      <label for="qqbot-site-public-url">{{ t('qqbot.sitePublicURL') }}</label>
      <NewFeatureBadge v-if="auth.user" :user-id="auth.user.id" :notice-id="NEW_FEATURE_NOTICES.qqbotSitePublicURL" />
    </div>
    <input id="qqbot-site-public-url" v-model.trim="url" class="input" type="url" placeholder="https://example.com" />
    <p class="text-sm text-gray-500">{{ t('qqbot.sitePublicURLHint') }}</p>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'

const url = defineModel<string>()
const auth = useAuthStore()
const { t } = useI18n()
</script>
