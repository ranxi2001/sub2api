<template>
  <BaseDialog :show="true" title="补偿与赠送" width="wide" :show-close-button="!busy" @close="close">
    <div class="space-y-4 text-sm text-gray-800 dark:text-dark-100">
      <nav class="flex gap-5 border-b border-gray-200 dark:border-dark-600" aria-label="补偿管理">
        <button v-for="t in tabs" :key="t.key" type="button" :disabled="busy" class="border-b-2 px-1 pb-2 font-medium"
          :class="tab===t.key?'border-primary-500 text-primary-600':'border-transparent text-gray-500'" @click="tab=t.key;issue=''">{{ t.name }}</button>
      </nav>
      <p v-if="issue" role="alert" class="rounded-lg bg-red-50 p-3 text-red-700">{{ issue }}</p>
      <p v-if="result" role="status" class="rounded-lg bg-emerald-50 p-3 text-emerald-800">{{ result }}</p>
      <p v-if="!data && !issue">正在核对余额记录…</p>
      <template v-if="data">
        <template v-if="tab==='new'">
          <fieldset :disabled="busy" class="grid gap-5 md:grid-cols-2">
            <section class="min-w-0 space-y-3">
              <div class="grid grid-cols-2 gap-3">
                <label>类型
                  <select v-model="kind" class="input mt-1"><option value="compensation">补偿</option><option value="gift">赠送</option></select>
                </label>
                <label>每人金额（美元）<input class="input mt-1" v-model.trim="amount" inputmode="decimal" placeholder="例如 10.00" /></label>
              </div>
              <label class="block">活动名称（用户可见）
                <input v-model.trim="label" class="input mt-1" maxlength="100" placeholder="例如 元旦活动 2027" />
              </label>
              <p class="text-xs text-gray-500">同一用户不能重复领取同名活动。发放后不可直接撤回。</p>
              <div class="flex flex-wrap items-center gap-4">
                <label><input type="radio" v-model="permanent" :value="false" /> 限时</label>
                <label><input type="radio" v-model="permanent" :value="true" /> 永久</label>
              </div>
              <label v-if="!permanent" class="block">有效期（整数小时）
                <input v-model.number="hours" type="number" min="1" max="87600" step="1" class="input mt-1" />
              </label>
              <p v-if="!permanent" class="text-xs leading-5 text-gray-500">从到账起算，优先抵扣个人钱包消费。到期只收回未用部分。同一用户限时活动不能重叠。</p>
              <p v-else class="text-xs text-amber-600">永久额度直接增加余额，不会自动回收。</p>
              <p class="text-xs text-gray-500">不计入累计充值，不触发返佣，不自动发邮件。</p>
            </section>
            <section class="min-w-0 space-y-2">
              <div class="flex justify-between gap-2">
                <strong>活跃普通用户 · 已选 {{ selected.length }} 人</strong>
                <button type="button" class="text-primary-600" @click="toggleAll">{{ allSelected?'清空选择':'全选可发用户' }}</button>
              </div>
              <input v-model.trim="query" type="search" class="input" placeholder="搜索用户 ID 或名称" />
              <div class="max-h-60 overflow-auto rounded-lg border border-gray-200 dark:border-dark-600">
                <label v-for="u in filtered" :key="u.id" class="flex items-center gap-2 border-b border-gray-100 p-3 last:border-0 dark:border-dark-700">
                  <input type="checkbox" v-model="selected" :value="u.id" :disabled="blocked(u)" />
                  <span class="break-all">#{{ u.id }} · {{ u.name }}</span>
                  <span v-if="blocked(u)" class="ml-auto shrink-0 text-xs text-amber-600">{{ duplicate(u.id)?'已领同名活动':'限时待结算' }}</span>
                </label>
                <p v-if="!filtered.length" class="p-3 text-gray-500">没有符合条件的用户</p>
              </div>
              <p v-if="query" class="text-xs text-gray-500">全选仅选中搜索结果中可发的用户，替换之前的选择。</p>
              <p v-if="!permanent && people.some(u=>u.has_timed)" class="text-xs leading-5 text-amber-600">灰色用户已有未结算额度，请先在发放记录中查看。</p>
            </section>
          </fieldset>
          <div class="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-gray-50 p-3 dark:bg-dark-900">
            <span>{{ selected.length }} 人 · {{ duration }}</span>
            <strong>合计 {{ total }}</strong>
          </div>
        </template>
        <template v-else-if="tab==='review'">
          <h4 class="text-base font-semibold">请核实本次{{ kind==='gift'?'赠送':'补偿' }}</h4>
          <p class="break-all">{{ label }} · {{ duration }}</p>
          <p class="text-lg font-semibold">{{ selected.length }} 人 × {{ giftUSD(amount) }} = {{ total }}</p>
          <p class="max-h-48 overflow-auto break-all rounded-lg border p-3">{{ names }}</p>
          <p class="text-amber-600">确认后将直接增加上述用户的可用余额。此操作不会发送邮件。</p>
          <label class="flex items-center gap-2"><input v-model="ack" type="checkbox" :disabled="busy" /> 已核对名单、金额和有效期</label>
        </template>
        <template v-else>
          <div class="flex flex-wrap items-center justify-between gap-2">
            <p>共 {{ data.rows.length }} 笔 · 时间为北京时间</p>
            <input v-model.trim="historyQuery" type="search" class="input max-w-xs" placeholder="搜索用户 ID 或活动名称" />
          </div>
          <GiftRows :rows="records.slice(0,limit)" :now="data.now" admin />
          <button v-if="records.length>limit" class="btn btn-secondary" @click="limit+=20">查看更多</button>
        </template>
      </template>
    </div>
    <template #footer>
      <button v-if="tab==='review'" class="btn btn-secondary" :disabled="busy" @click="tab='new';issue=''">返回核对</button>
      <button v-else class="btn btn-secondary" :disabled="busy" @click="close">关闭</button>
      <button v-if="tab==='new' && data" class="btn btn-primary" :disabled="!valid || busy" @click="review">预览发放</button>
      <button v-else-if="tab==='review'" class="btn btn-primary" :disabled="!valid || !ack || busy" @click="send">{{ busy?'正在核对…':'确认发放 '+total }}</button>
      <button v-else class="btn btn-primary" :disabled="busy" @click="reload">刷新记录</button>
    </template>
  </BaseDialog>
  <TotpStepUpDialog :controller="stepUp" />
</template>
<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { useStepUp, isStepUpCancelled, isStepUpBlocked } from '@/composables/useStepUp'
import { listGifts, grantGifts, giftUSD, type GiftPerson, type GiftPanel, type GiftRow } from '@/api/gifts'
import GiftRows from '@/components/gifts/GiftRows.vue'
const props=defineProps<{initialIds:number[]}>()
const emit=defineEmits<{close:[];success:[]}>()
const tabs=[{key:'new',name:'新建发放'},{key:'history',name:'发放记录'}] as const
const tab=ref<'new'|'review'|'history'>(props.initialIds.length?'new':'history')
const stepUp=useStepUp()
const data=ref<GiftPanel>()
const people=computed(()=>data.value?.people||[])
const issue=ref('')
const result=ref('')
const busy=ref(false)
const ack=ref(false)
const selected=ref<number[]>([])
const kind=ref<GiftRow['kind']>('compensation')
const amount=ref('')
const label=ref('')
const permanent=ref(false)
const hours=ref(72)
const query=ref('')
const historyQuery=ref('')
const limit=ref(20)
const records=computed(()=>(data.value?.rows||[]).filter(r=>!historyQuery.value||r.label.includes(historyQuery.value)||String(r.user_id)===historyQuery.value.replace(/^#/,'')))
const duplicate=(id:number)=>data.value?.rows.some(r=>r.user_id===id&&r.label===label.value)
const blocked=(p:GiftPerson)=>Boolean(duplicate(p.id)||(!permanent.value&&p.has_timed))
const filtered=computed(()=>people.value.filter(u=>!query.value||u.name.toLowerCase().includes(query.value.toLowerCase())||String(u.id)===query.value.replace(/^#/,'')))
const eligible=computed(()=>filtered.value.filter(p=>!blocked(p)).map(p=>p.id))
const allSelected=computed(()=>selected.value.length>0&&selected.value.length===eligible.value.length&&eligible.value.every(id=>selected.value.includes(id)))
function toggleAll(){selected.value=allSelected.value?[]:[...eligible.value]}
watch([permanent,label],()=>{selected.value=selected.value.filter(id=>people.value.some(u=>u.id===id&&!blocked(u)))})
const moneyOK=computed(()=>/^(0|[1-9]\d{0,7})(\.\d{1,2})?$/.test(amount.value)&&Number(amount.value)>0)
const total=computed(()=>moneyOK.value?giftUSD(String(Math.round(Number(amount.value)*100)*selected.value.length/100)):'$0.00')
const duration=computed(()=>permanent.value?'永久有效':hours.value+' 小时')
const names=computed(()=>people.value.filter(p=>selected.value.includes(p.id)).map(p=>'#'+p.id+' '+p.name).join('、'))
const valid=computed(()=>moneyOK.value&&label.value.length>0&&selected.value.length>0&&selected.value.length<=500&&selected.value.every(id=>people.value.some(u=>u.id===id&&!blocked(u)))&&(permanent.value||Number.isInteger(hours.value)&&hours.value>0&&hours.value<=87600))
let batch=''
function close(){if(!busy.value)emit('close')}
async function reload(){
  issue.value=''
  try{data.value=await listGifts(true)}catch{issue.value='读取失败，请检查主站管理员登录状态并刷新。'}
}
onMounted(async()=>{
 await reload()
 selected.value=people.value.filter(p=>props.initialIds.includes(p.id)&&!blocked(p)).map(p=>p.id)
})
function review(){
 if(!valid.value||busy.value)return
 batch=crypto.randomUUID();ack.value=false;result.value='';issue.value='';tab.value='review'
}
async function send(){
 if(!valid.value||!ack.value||busy.value||tab.value!=='review')return
 busy.value=true;issue.value=''
 const payload={batch_id:batch,user_ids:[...selected.value],amount:amount.value,kind:kind.value,label:label.value,hours:permanent.value?0:hours.value,permanent:permanent.value,confirm:true}
 try{
  const r=await stepUp.run(()=>grantGifts(payload))
  result.value=r.replayed?'此批次已处理，没有再次发放。':'已向 '+r.recipients+' 人发放，共 '+total.value+'。'
  selected.value=[];historyQuery.value='';amount.value='';label.value='';permanent.value=false;tab.value='history'
  emit('success')
  await reload()
 }catch(e){
  if(isStepUpCancelled(e))return
  issue.value=isStepUpBlocked(e)?'需要先完成管理员二次验证设置。':(e as {message?:string}).message||'结果未确认，请先检查发放记录。'
 }finally{ack.value=false;busy.value=false}
}
</script>
