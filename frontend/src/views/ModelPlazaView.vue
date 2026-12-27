<template>
  <!-- 后台内嵌形态:?embedded=1 且已登录,套完整后台布局 -->
  <AppLayout v-if="isEmbedded">
    <ModelPlazaContent v-model:query="query" :mode="mode" :response="data" :loading="loading" :error="loadFailed" embedded />
  </AppLayout>

  <!-- 独立形态:自带导航条(logo/站名 + 登录/回后台) -->
  <div v-else class="min-h-screen bg-gray-50 dark:bg-dark-950">
    <PlazaNavBar />
    <main class="mx-auto px-4 py-6 sm:px-6 lg:px-8 lg:py-8" :class="mode === 'v2' ? 'max-w-[1600px]' : 'max-w-7xl'">
      <ModelPlazaContent v-model:query="query" :mode="mode" :response="data" :loading="loading" :error="loadFailed" />
    </main>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import PlazaNavBar from '@/components/modelPlaza/PlazaNavBar.vue'
import ModelPlazaContent from '@/components/modelPlaza/ModelPlazaContent.vue'
import { getModelPlaza, type ModelPlazaResponse } from '@/api/modelPlaza'
import { plazaQueryKeys, type PlazaQuery } from '@/components/modelPlaza/plazaQuery'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'

const route = useRoute()
const router = useRouter()
const appStore = useAppStore()
const authStore = useAuthStore()

// embedded=1 但未登录(如转发的链接)自动降级为独立形态。
const isEmbedded = computed(() => route.query.embedded === '1' && authStore.isAuthenticated)

const query = computed<PlazaQuery>({
  get: () => Object.fromEntries(plazaQueryKeys.flatMap(key => typeof route.query[key] === 'string' ? [[key, route.query[key]]] : [])),
  set: next => {
    const others = Object.fromEntries(Object.entries(route.query).filter(([key]) => !plazaQueryKeys.includes(key)))
    const target = { query: { ...others, ...next }, hash: route.hash }
    // Opening a model adds a step, so that Back closes it. Filters do not fill the history.
    void (next.model && !route.query.model ? router.push(target) : router.replace(target))
  }
})

const data = ref<ModelPlazaResponse | null>(null)
const mode = computed(() => (data.value?.mode ?? appStore.cachedPublicSettings?.model_plaza_mode) === 'v2' ? 'v2' : 'v1')
const loading = ref(true)
const loadFailed = ref(false)

onMounted(async () => {
  // 独立形态导航条需要站点名/Logo;有 __APP_CONFIG__ 注入时同步命中缓存。
  void appStore.fetchPublicSettings()
  try {
    data.value = await getModelPlaza()
  } catch {
    loadFailed.value = true
  } finally {
    loading.value = false
  }
})
</script>
