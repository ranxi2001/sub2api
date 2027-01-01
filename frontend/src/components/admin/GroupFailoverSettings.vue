<template>
  <section class="card space-y-4 p-6" data-testid="group-failover-settings">
    <h2 class="flex items-center gap-2 text-lg font-semibold text-gray-900 dark:text-white">
      {{ text('多分组故障转移（实验性）', 'Cross-group failover (experimental)') }}
      <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.groupFailover" :user-id="userId" />
    </h2>
    <p class="text-sm text-gray-600 dark:text-gray-300">
      {{ text('默认关闭。仅对可安全重放的 OpenAI HTTP POST /v1/responses、/v1/chat/completions 文本请求生效：请求体 32 MiB 以内（仍受网关入口与请求体内存预算限制）、可独立处理，流式与非流式均可，允许声明由客户端执行的 function。尚无输出和用量时，本组无可用账号或出现可重试的上游错误，会立即换到下一个符合条件的已授权分组，不再先耗尽组内重试。', 'Off by default. Applies only to safely replayable OpenAI HTTP POST /v1/responses and /v1/chat/completions text requests: request body up to 32 MiB (still subject to the gateway entry limit and request-body memory budget), self-contained, streaming or non-streaming, and client-executed function declarations are allowed. While nothing has been output or metered, an empty account pool or a retryable upstream error switches to the next eligible authorized group right away instead of exhausting in-group retries first.') }}
    </p>
    <div class="flex items-center justify-between gap-4">
      <label for="group-failover">{{ text('启用跨分组故障转移', 'Enable cross-group failover') }}</label>
      <Toggle id="group-failover" :model-value="modelValue" :disabled="!multiGroupEnabled" @update:model-value="$emit('update:modelValue', $event)" />
    </div>
    <p v-if="!multiGroupEnabled" role="status" class="text-sm text-amber-700 dark:text-amber-300">
      {{ text('请先开启 API Key 多分组功能；此选项会保留，但暂不生效。', 'Enable API key multi-group binding first. This preference is retained but inactive.') }}
    </p>
    <ul class="list-disc space-y-2 pl-5 text-sm text-gray-600 dark:text-gray-300">
      <li>{{ text('不设固定的转移组数，每个分组至多尝试一次；最后一个分组沿用原有的组内重试和账号轮换兜底。流式请求在所有分组间共享 30 秒静默窗口，期间不发心跳；仅当还有备选分组、且能为本组和下一组各保留至少 5 秒时，才会因静默提前换组；其他明确的可重试错误在窗口结束前仍可换组。', 'There is no fixed group count: each group is tried at most once, and the last group keeps the existing in-group retries and account switching as its fallback. Streaming requests share one 30-second silence window across all groups, with no heartbeats during it. A silent group is cut early only when another group is available and at least 5 seconds can be kept for both this group and the next; other explicit retryable errors can still switch until the window ends.') }}</li>
      <li>{{ text('已发送到上游的请求可能被重放到其他分组。超时（含因静默提前切组）或断线不代表上游未处理，可能重复执行并产生额外上游费用；已有响应头、SSE、心跳或用量输出后不再跨组。现有响应头超时附加计费规则保留。', 'Requests already sent upstream may be replayed in another group. Timeouts (including early switches on silence) or disconnects do not prove the upstream did no work and can cause duplicate processing and additional upstream charges. No cross-group retry after client headers, SSE, keepalives or usage. Existing header-timeout retry surcharges are preserved.') }}</li>
      <li>{{ text('客户端取消、鉴权/计费/安全拒绝、已有输出或用量、资金不确定，以及依赖上游状态的请求（会话续接、托管工具执行、工具结果回传、媒体、压缩历史）不会跨组；WebSocket、Copilot SDK、不透明插件、区域计费等其他接口和不可重试错误按原流程处理。Key 绑定严格会话组时保留原规则。保存后最多约 5 秒生效。', 'Client cancellation, auth, billing or safety rejection, any output or usage, uncertain funding, and requests bound to upstream state (continuations, hosted tool execution, tool result submission, media, compacted history) never switch groups. WebSockets, the Copilot SDK, opaque plugins, regional metering, other endpoints and non-retryable errors keep the original flow. Keys bound to strict-session groups keep their original rules. Saved changes take up to about five seconds.') }}</li>
      <li>{{ text('带有效显式会话 ID 的合格请求，成功后优先复用同组同账号；成功续期一小时，原组恢复不主动切回。按 Key、模型、接口、服务档位及会话隔离，不依赖质量路由开关。无会话 ID 不猜测绑定；这只是路由粘性，不保证上游缓存命中。', 'Eligible requests with a valid explicit session ID prefer the last successful group and account for one hour, renewed only on success. Recovery of the original group does not trigger a switch back. Scoped by key, model, endpoint, service tier and session, independently of quality routing. No inferred session binding without an ID; upstream cache hits are not guaranteed.') }}</li>
      <li>{{ text('仅使用当前 Key 已绑定且仍获授权的分组，并重新检查目标分组权限与计费资格；按最终使用分组计费，价格可能不同。', 'Only groups bound to the current key and still authorized are eligible. Target permissions and billing eligibility are checked again. The final group determines billing and may have a different price.') }}</li>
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
