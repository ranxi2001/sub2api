<template>
  <section v-if="data?.rows?.length" class="card space-y-3 p-4 text-gray-800 dark:text-dark-100" aria-label="我的补偿与赠送">
    <div class="flex items-center justify-between gap-2">
      <h3 class="font-semibold">我的补偿与赠送</h3>
      <button type="button" class="text-sm text-primary-600" @click="refresh">刷新记录</button>
    </div>
    <p class="text-xs leading-5 text-gray-500 dark:text-dark-300">赠送金额已包含在总余额中。限时额度优先抵扣个人钱包消费，到期仅回收未用部分。数据按结算记录显示，时间均为北京时间。</p>
    <p v-if="failed" role="alert" class="text-xs text-amber-600">刷新失败，当前为上次查询结果。</p>
    <GiftRows :rows="visible" :now="data.now" />
    <button v-if="data.rows.length>2" class="text-sm text-primary-600" @click="all=!all">{{ all?'收起':'查看全部 '+data.rows.length+' 笔' }}</button>
  </section>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { listGifts, type GiftPanel } from '@/api/gifts'
import GiftRows from './GiftRows.vue'
const data=ref<GiftPanel>()
const failed=ref(false)
const all=ref(false)
let busy=false
const visible=computed(()=>{
  const rows=[...(data.value?.rows||[])]
  if(all.value)return rows
  const live=(row:typeof rows[number])=>row.expires_at&&!row.closed_at?1:0
  return rows.sort((a,b)=>live(b)-live(a)).slice(0,2)
})
async function refresh(){
  if(busy)return
  busy=true
  try{data.value=await listGifts();failed.value=false}
  catch{failed.value=true}
  finally{busy=false}
}
onMounted(refresh)
const timer=window.setInterval(()=>{if(!document.hidden&&data.value?.rows?.some(r=>r.expires_at&&!r.closed_at))void refresh()},30000)
onUnmounted(()=>window.clearInterval(timer))
</script>
