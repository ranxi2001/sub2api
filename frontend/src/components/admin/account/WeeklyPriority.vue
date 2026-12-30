<template>
  <button type="button" class="btn btn-secondary" @click="open">
    七天额度分流
  </button>
  <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.weeklyPriority" :user-id="userId" compact />
  <BaseDialog :show="visible" title="七天额度分流" :show-close-button="!busy" @close="close">
    <div class="space-y-4 text-sm">
      <p v-if="error" role="alert" class="text-red-500">{{ error }}</p>
      <p v-if="!panel && busy">正在读取账号…</p>
      <template v-if="panel">
        <div class="rounded-lg bg-gray-100 p-3 dark:bg-gray-800">
          <strong>{{ panel.enabled ? (panel.until ? '同级分流' : '规则已开启') : '规则已关闭' }}</strong>
          <p>{{ panel.reason }} · 最近检查 {{ date(panel.checked) }}</p>
          <p v-if="panel.changed">上次调整 {{ date(panel.changed) }} · {{ panel.transition }}</p>
          <p v-if="panel.until">分流至 {{ date(panel.until) }}</p>
        </div>
        <label class="flex items-center gap-2"><input v-model="form.enabled" type="checkbox" />启用自动调度</label>
        <label v-for="key in keys" :key="key" class="block">
          {{ key === 'primary' ? '优先账号（固定为 1）' : '分流账号（平时为 2，触发后为 1）' }}
          <select v-model.number="form[key]" class="input mt-1 w-full">
            <option disabled :value="0">选择账号</option>
            <option v-for="a in panel.accounts" :key="a.id" :value="a.id">
              #{{ a.id }} {{ a.name }} · 当前优先级 {{ a.priority }}
            </option>
          </select>
        </label>
        <p v-if="primary">七天已用 {{ primary.used ? primary.used + '%' : '未知' }} · 重置 {{ date(primary.reset) }}<br>用量更新时间 {{ date(primary.updated) }}</p>
        <p v-if="Number(primary?.pause) > 0" class="text-amber-600">优先账号另设了 {{ Number(primary?.pause) * 100 }}% 自动暂停，可能提前停止调度。请核对账号设置。</p>
        <label class="block">七天已用达到多少时分流（%）
          <input v-model.number="form.threshold" class="input mt-1 w-full" type="number" min="1" max="100" step="1">
        </label>
        <p class="text-gray-500">每分钟读取已有用量。同级时按现有调度分配，重置后恢复。修改账号或阈值会重新判断。关闭规则或移出账号会保留其当前优先级。</p>
        <p v-if="form.enabled && form.primary && form.primary === form.backup" class="text-red-500">请选择两个不同账号。</p>
        <p v-if="saved" role="status">已保存 · {{ panel.reason }}</p>
      </template>
      <div class="flex justify-end gap-2">
        <button class="btn btn-secondary" :disabled="busy" @click="open">重新读取</button>
        <button class="btn btn-primary" :disabled="busy || !panel || !valid" @click="save">保存并应用</button>
      </div>
    </div>
  </BaseDialog>
  <TotpStepUpDialog :controller="stepUp" />
</template>
<script setup lang="ts">
import { computed, ref } from 'vue'
import { apiClient } from '@/api/client'
import BaseDialog from '@/components/common/BaseDialog.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { useStepUp, isStepUpCancelled } from '@/composables/useStepUp'
defineProps<{ userId?: number }>()
const emit = defineEmits(['saved'])
const keys = ['primary', 'backup'] as const
const form = ref({ primary: 0, backup: 0, threshold: 75, enabled: false, revision: 0 })
interface Account { id:number; name:string; priority:number; used:string; reset:string; updated:string; pause:string }
type Panel = typeof form.value & { accounts:Account[]; checked:string|null; changed:string|null; until:string|null; transition:string; reason:string }
const panel = ref<Panel>()
const visible = ref(false), busy = ref(false), saved = ref(false), error = ref('')
const stepUp = useStepUp()
const primary = computed(() => panel.value?.accounts.find(a => a.id === form.value.primary))
const valid = computed(() => {
  const f = form.value
  return !f.enabled || (f.primary > 0 && f.backup > 0 && f.primary !== f.backup && Number.isInteger(f.threshold) && f.threshold >= 1 && f.threshold <= 100)
})
const date = (s:string|null) => s ? new Date(s).toLocaleString() : '暂无'
const url = '/admin/weekly-priority'
function close() { if (!busy.value) visible.value=false }
function open() { visible.value=true; panel.value=undefined; void request(false) }
function save() { void request(true) }
async function request(write:boolean) {
  busy.value=true
  saved.value=false
  error.value=''
  try {
    const input = { ...form.value }
    const result = write ? await stepUp.run(() => apiClient.put<Panel>(url,input)) : await apiClient.get<Panel>(url)
    const {primary,backup,threshold,enabled,revision}=result.data
    panel.value=result.data
    form.value={primary,backup,threshold,enabled,revision}
    if(write){ saved.value=true; emit('saved') }
  } catch(e) {
    if(!isStepUpCancelled(e)) error.value=(e as Error).message || '请重新读取后再试'
  } finally { busy.value=false }
}
</script>
