<template>
  <section class="card space-y-4 p-6" data-testid="group-quality-routing-settings">
    <h2 class="flex items-center gap-2 text-lg font-semibold text-gray-900 dark:text-white">
      {{ text('多分组质量路由', 'Multi-group quality routing') }}
      <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.groupQualityRouting" :user-id="userId" />
    </h2>
    <p class="text-sm text-gray-600 dark:text-gray-300">
      {{ text('默认关闭，沿用可用性、有效倍率与负载选组。启用后，新会话按成功率、缓存率、首字时间、有效倍率及 Key 分组顺序评分，并保持会话分组。', 'Off by default: use availability, effective multiplier and load. When enabled, new sessions are ranked by success rate, cache rate, first-token latency, effective multiplier and key group order, then stay with their group.') }}
    </p>
    <div class="flex items-center justify-between gap-4">
      <label for="group-quality-routing">{{ text('启用质量评分与会话黏性（实验性）', 'Enable quality scoring and session affinity (experimental)') }}</label>
      <Toggle id="group-quality-routing" :model-value="modelValue" :disabled="!multiGroupEnabled" @update:model-value="$emit('update:modelValue', $event)" />
    </div>
    <p v-if="!multiGroupEnabled" role="status" class="text-sm text-amber-700 dark:text-amber-300">{{ text('请先开启 API Key 多分组功能；此选项会保留，但暂不生效。', 'Enable API key multi-group binding first. This preference is retained but inactive.') }}</p>
    <ul class="list-disc space-y-2 pl-5 text-sm text-gray-600 dark:text-gray-300">
      <li>{{ text('权重：成功率 30%、缓存率 20%、首字时间 10%、倍率 20%、分组顺序 20%。不足 20 个样本或超过 5 分钟未更新的数据按未知处理。这些权重尚未通过生产流量回放校准。', 'Weights: success 30%, cache 20%, latency 10%, multiplier 20%, order 20%. Fewer than 20 samples or data older than five minutes are unknown. These weights have not been calibrated against production traffic.') }}</li>
      <li>{{ text('会话分组仍须通过授权、模型、协议与容量检查；失败、容量不足、有效倍率变化或明显不健康时重新选择。每个请求按实际使用的分组当前价格计费，可能不再选择最低倍率。', 'Affinity still requires authorization, model, protocol and capacity checks. Failures, capacity loss, multiplier changes or poor health trigger reconsideration. Each request uses its selected group’s current prices; the lowest multiplier is not guaranteed.') }}</li>
      <li>{{ text('只使用显式会话标识，绑定保留一小时。Redis 故障退回评分。WS 仅在握手携带 model 时评分，连接内不跨组；已有响应历史不参与新策略。保存后最多约 5 秒生效，关闭后恢复原策略。', 'Explicit session identifiers only; bindings last one hour. Redis failure falls back to scoring. WS scoring requires model in the handshake; a connection never changes groups. Existing response history retains legacy routing. Saved changes take up to about five seconds; disable to restore the previous policy.') }}</li>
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
