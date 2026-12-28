import { computed, ref, watch } from 'vue'
import { adminAPI } from '@/api/admin'
import { useAuthStore } from '@/stores/auth'
import type { Account, NativeIpv6Status, Proxy } from '@/types'

export interface AccountNativeIpv6 {
  userId?: number
  currentProxyId?: number | null
  status: NativeIpv6Status | null
  allocating: boolean
  allocate: () => Promise<number | null>
}

// Keep new exits for the lifetime of the dialog, including the return from OAuth step two.
export function useAccountProxies(props: { supplier?: boolean; show: boolean; proxies: Proxy[]; account?: Account | null }) {
  const auth = useAuthStore()
  const enabled = computed(() => props.show && !props.supplier && auth.isAdmin && !props.account?.parent_account_id)
  const status = ref<NativeIpv6Status | null>(null)
  const allocated = ref<Proxy[]>([])
  const allocating = ref(false)
  let generation = 0
  let pending: Promise<void> | undefined

  async function loadStatus() {
    const current = generation
    const result = await adminAPI.proxies.getNativeIpv6Status()
    if (generation === current) status.value = result
  }

  watch([enabled, () => props.account?.id], ([active], _, onCleanup) => {
    onCleanup(() => { generation++ })
    status.value = null
    allocated.value = []
    allocating.value = false
    const request = active ? loadStatus() : undefined
    pending = request
    // The regular proxy picker must still work if the status endpoint is unavailable.
    request?.catch(() => { if (request === pending) pending = undefined })
  }, { immediate: true })

  async function ensureStatus() {
    if (!enabled.value || status.value) return
    await (pending ?? loadStatus())
  }

  async function allocate() {
    if (!enabled.value || !status.value?.available || allocating.value) return null
    const current = generation
    allocating.value = true
    try {
      const proxy = await adminAPI.proxies.allocateNativeIpv6()
      if (generation !== current) return null
      allocated.value.unshift(proxy)
      return proxy.id
    } finally {
      if (generation === current) allocating.value = false
    }
  }

  const proxyOptions = computed(() => {
    const own = props.account?.proxy
    const additions = allocated.value.filter(p => !props.proxies.some(item => item.id === p.id))
    if (own?.protocol === 'ipv6' && own.id === props.account?.proxy_id && !props.proxies.some(p => p.id === own.id)) {
      additions.push(own)
    }
    return additions.length ? [...additions, ...props.proxies] : props.proxies
  })
  const nativeIpv6 = computed<AccountNativeIpv6 | undefined>(() => enabled.value ? {
    userId: auth.user?.id,
    currentProxyId: props.account?.proxy_id,
    status: status.value,
    allocating: allocating.value,
    allocate
  } : undefined)

  return { proxyOptions, nativeIpv6, ensureStatus }
}
