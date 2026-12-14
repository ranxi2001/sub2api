<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import AppAuthorization from './AppAuthorization.vue'
import AppManagement from './AppManagement.vue'

const auth = useAuthStore()
const route = useRoute()
const stale = ref(false)

function storage(event: StorageEvent) {
  if (!event.key || (event.key === 'auth_token' && !event.newValue)) stale.value = true
  if (event.key !== 'auth_user') return
  try {
    if (!event.newValue || JSON.parse(event.newValue).id !== auth.user?.id) stale.value = true
  } catch { stale.value = true }
}
onMounted(() => window.addEventListener('storage', storage))
onBeforeUnmount(() => window.removeEventListener('storage', storage))
</script>

<template>
  <template v-if="auth.user && !stale">
    <AppAuthorization v-if="route.name === 'AppOAuthAuthorize'" :key="`${auth.user.id}:${route.fullPath}`" />
    <AppManagement v-else :key="`${auth.user.id}:${route.name?.toString()}`" :admin="route.name === 'OAuthApps'" />
  </template>
  <p v-else class="p-6 text-center" role="alert">{{ $t('apps.accountChanged') }}</p>
</template>
