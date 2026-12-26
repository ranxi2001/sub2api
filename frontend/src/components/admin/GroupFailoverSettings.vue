<template>
  <section class="card space-y-4 p-6" data-testid="group-failover-settings">
    <h2 class="flex items-center gap-2 text-lg font-semibold text-gray-900 dark:text-white">
      {{ text('多分组故障转移（实验性）', 'Cross-group failover (experimental)') }}
      <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.groupFailover" :user-id="userId" />
    </h2>
    <p class="text-sm text-gray-600 dark:text-gray-300">
      {{ text('默认关闭。对受限的独立纯文本 HTTP POST /v1/responses 请求，先执行原有组内重试和账号轮换；本组候选或原有重试预算耗尽、最终失败且尚未向客户端输出时，才尝试下一个已授权分组。最多尝试三个不同分组。', 'Off by default. Restricted standalone text-only HTTP POST /v1/responses requests keep existing same-account retries and in-group account switching first. Only after the existing group retry flow ends in an eligible failure, before any client output, may they try the next approved group. At most three distinct groups are attempted.') }}
    </p>
    <div class="flex items-center justify-between gap-4">
      <label for="group-failover">{{ text('启用跨分组故障转移', 'Enable cross-group failover') }}</label>
      <Toggle id="group-failover" :model-value="modelValue" :disabled="!multiGroupEnabled" @update:model-value="$emit('update:modelValue', $event)" />
    </div>
    <p v-if="!multiGroupEnabled" role="status" class="text-sm text-amber-700 dark:text-amber-300">
      {{ text('请先开启 API Key 多分组功能；此选项会保留，但暂不生效。', 'Enable API key multi-group binding first. This preference is retained but inactive.') }}
    </p>
    <ul class="list-disc space-y-2 pl-5 text-sm text-gray-600 dark:text-gray-300">
      <li>{{ text('带有效显式会话 ID 的合格请求，成功后优先复用同组同账号；成功续期一小时，原组恢复不主动切回。按 Key、模型、接口、服务档位及会话隔离，不依赖质量路由开关。无会话 ID 不猜测绑定；这只是路由粘性，不保证上游缓存命中。', 'Eligible requests with a valid explicit session ID prefer the last successful group and account for one hour, renewed only on success. Recovery of the original group does not trigger a switch back. Scoped by key, model, endpoint, service tier and session, independently of quality routing. No inferred session binding without an ID; upstream cache hits are not guaranteed.') }}</li>
      <li>{{ text('仅使用当前 Key 已绑定且仍获授权的分组，并重新检查目标分组权限与计费资格；按最终使用分组计费，价格可能不同。', 'Only groups bound to the current key and still authorized are eligible. Target permissions and billing eligibility are checked again. The final group determines billing and may have a different price.') }}</li>
      <li>{{ text('可重放已发送但未向客户端输出的请求。超时或断线不代表上游未处理，可能重复执行并产生额外上游费用；已有响应头、SSE 或心跳输出后不再跨组。现有响应头超时附加计费规则保留。', 'Already-dispatched requests may be replayed before client output. Timeouts or disconnects can cause duplicate processing and additional upstream charges. No cross-group retry after client headers, SSE or keepalives. Existing header-timeout retry surcharges are preserved.') }}</li>
      <li>{{ text('鉴权/安全/额度拒绝、取消、部分用量或资金不确定时停止。Key 绑定严格会话组时保留原规则。WebSocket、会话续接、工具、媒体、压缩、Copilot SDK、区域计费及不透明插件不参与上游错误跨组。保存后最多约 5 秒生效。', 'Auth, safety or quota rejection, cancellation, partial usage and uncertain funding remain terminal. Keys bound to strict-session groups keep their original rules. Not for WebSockets, continuations, tools, media, compaction, Copilot SDK, regional metering or opaque plugins. Saved changes take up to about five seconds.') }}</li>
    </ul>
  </section>
</template>
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'

defineProps<{ modelValue: boolean; multiGroupEnabled: boolean; userId?: number | null }>()
defineEmits<{ 'update:modelValue': [value: boolean] }>()
const { locale } = useI18n()
const text = (zh: string, en: string) => locale.value.startsWith('zh') ? zh : en
</script>
