<template>
  <AppLayout>
    <main class="space-y-5">
      <header>
        <div class="flex items-center gap-2">
          <h1 class="text-2xl font-semibold">{{ t('customUpstream.title') }}</h1>
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.customUpstream" :user-id="auth.user?.id" />
        </div>
        <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t('customUpstream.desc') }}</p>
      </header>
      <nav class="flex gap-2 border-b dark:border-dark-700" role="tablist">
        <button
          v-for="name in tabs" :key="name" type="button" role="tab" :aria-selected="tab === name" class="border-b-2 px-3 py-2.5 text-sm font-medium"
          :class="tab === name ? 'border-primary-500 text-primary-600 dark:text-primary-400' : 'border-transparent'" :data-testid="'tab-' + name" @click="choose(name)"
        >{{ t('customUpstream.tabs.' + name) }}</button>
      </nav>
      <CustomApiList v-if="tab === 'apis'" />
      <RewriteRules v-else ref="rewrites" />
    </main>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import CustomApiList from '@/components/admin/customUpstream/CustomApiList.vue'
import RewriteRules from '@/components/admin/customUpstream/RewriteRules.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'

const { t } = useI18n()
const auth = useAuthStore()
const route = useRoute()
const router = useRouter()
const tabs = ['apis', 'rewrites'] as const
const tab = computed(() => route.query.tab === 'rewrites' ? 'rewrites' : 'apis')
const rewrites = ref<InstanceType<typeof RewriteRules>>()
function choose(name: typeof tabs[number]) {
  if (name === tab.value || rewrites.value?.dirty && !window.confirm(t('customUpstream.rewrite.leave'))) return
  router.replace({ query: name === 'apis' ? {} : { tab: name } })
}
</script>
