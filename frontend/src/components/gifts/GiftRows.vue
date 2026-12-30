<template>
  <div class="space-y-3">
    <div v-if="!rows.length" class="rounded-xl border border-dashed border-gray-300 p-6 text-center text-sm text-gray-500">暂无发放记录</div>
    <article v-for="g in rows" :key="g.id" class="rounded-xl border border-gray-200 bg-white p-4 dark:border-dark-600 dark:bg-dark-800">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-2">
          <span class="rounded-md bg-primary-50 px-2 py-1 text-xs font-medium text-primary-700 dark:bg-primary-900/40 dark:text-primary-300">{{ g.kind === 'gift' ? '赠送' : '补偿' }}</span>
          <strong v-if="admin" class="text-sm">#{{ g.user_id }}</strong>
          <strong class="break-all text-sm">{{ g.label }}</strong>
        </div>
        <span class="font-mono text-xs tabular-nums" :class="!g.closed_at && g.expires_at ? 'text-amber-600' : 'text-gray-500'">{{ giftClock(g,clock) }}</span>
      </div>
      <div class="my-3 flex flex-wrap gap-x-7 gap-y-2 text-sm tabular-nums">
        <span>到账 <b class="text-emerald-600">+{{ giftUSD(g.amount) }}</b></span>
        <template v-if="g.expires_at">
          <span>已抵扣 {{ giftUSD(g.used) }}</span>
          <span v-if="g.closed_at">已回收 {{ giftUSD(g.reclaimed) }}</span>
          <span v-else-if="Date.parse(g.expires_at)>clock">可用 <b>{{ giftUSD(g.remaining) }}</b></span>
          <span v-else>待核对未使用部分</span>
        </template>
      </div>
      <div class="flex flex-wrap gap-x-4 gap-y-1 text-xs text-gray-500 dark:text-dark-400">
        <span>{{ giftTime(g.issued_at) }} 发放</span>
        <span v-if="g.expires_at">{{ giftTime(g.expires_at) }} 到期</span>
        <span v-if="g.closed_at">{{ giftTime(g.closed_at) }} 结算</span>
        <span v-if="admin && g.actor_id">操作人 #{{ g.actor_id }}</span>
      </div>
    </article>
  </div>
</template>

<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import { giftTime, giftUSD, giftClock, type GiftRow } from '@/api/gifts'
const props=defineProps<{ rows: GiftRow[]; now: string; admin?: boolean }>()
const clock=ref(Date.now())
let offset=0
watch(()=>props.now,v=>{
  offset=Date.parse(v)-Date.now()
  clock.value=Date.now()+offset
},{immediate:true})
const timer=window.setInterval(()=>{clock.value=Date.now()+offset},1000)
onUnmounted(()=>window.clearInterval(timer))
</script>
