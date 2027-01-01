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
      <OpsSideTabs
        :model-value="tab" :items="items" id-prefix="custom-upstream"
        :aria-label="t('customUpstream.title')" @update:model-value="choose"
      >
        <div class="[container-type:inline-size]" :id="'custom-upstream-panel-' + tab" role="tabpanel" :aria-labelledby="'custom-upstream-tab-' + tab">
          <CustomApiList v-if="tab === 'apis'" />
          <RewriteRules v-else ref="rewrites" />
        </div>
      </OpsSideTabs>
    </main>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import CustomApiList from '@/components/admin/customUpstream/CustomApiList.vue'
import RewriteRules from '@/components/admin/customUpstream/RewriteRules.vue'
import OpsSideTabs from '@/components/admin/operations/OpsSideTabs.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'

const { t } = useI18n()
const auth = useAuthStore()
const route = useRoute()
const router = useRouter()
const items = computed(() => ['apis', 'rewrites'].map(key => ({
  key, label: t('customUpstream.tabs.' + key), testid: 'tab-' + key
})))
const tab = computed(() => route.query.tab === 'rewrites' ? 'rewrites' : 'apis')
const rewrites = ref<InstanceType<typeof RewriteRules>>()
function choose(name: string) {
  if (name !== 'apis' && name !== 'rewrites') return
  if (name === tab.value || rewrites.value?.dirty && !window.confirm(t('customUpstream.rewrite.leave'))) return
  router.replace({ query: name === 'apis' ? {} : { tab: name } })
}
</script>
