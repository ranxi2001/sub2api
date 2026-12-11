<template>
  <!-- Variant A: Step 2 Provider-Specific Interactive DNS Setup Tutorial -->
  <div
    v-if="variant === 'provider-steps'"
    class="rounded-xl border border-default bg-elevated/40 p-3.5 space-y-3"
    data-testid="domain-provider-guide"
  >
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex items-center gap-1.5 text-xs font-semibold text-highlighted">
        <UIcon name="i-lucide-book-open" class="size-4 text-primary shrink-0" aria-hidden="true" />
        <span>{{ t('subsiteAdmin.domains.guide.title') }}</span>
      </div>
      <UButton
        size="xs"
        color="neutral"
        variant="ghost"
        :icon="expanded ? 'i-lucide-chevron-up' : 'i-lucide-chevron-down'"
        :label="expanded ? t('subsiteAdmin.domains.guide.toggleHide') : t('subsiteAdmin.domains.guide.toggleShow')"
        data-testid="domain-guide-toggle-btn"
        @click="expanded = !expanded"
      />
    </div>

    <div v-if="expanded" class="space-y-3">
      <div class="space-y-1.5">
        <p class="text-[11px] text-muted">{{ t('subsiteAdmin.domains.guide.providerSwitchHint') }}</p>
        <div class="grid grid-cols-2 gap-1.5 sm:flex sm:flex-wrap" role="group" :aria-label="t('subsiteAdmin.domains.providerLabel')">
          <button
            v-for="item in providerOptions"
            :key="item.value"
            type="button"
            :class="[
              'inline-flex h-8 cursor-pointer items-center justify-center gap-1 rounded-lg border px-2.5 text-xs font-medium transition-colors sm:h-7',
              provider === item.value
                ? 'border-primary/50 bg-primary/10 text-primary dark:bg-primary/15'
                : 'border-default bg-default text-muted hover:border-accented hover:text-highlighted',
            ]"
            :aria-pressed="provider === item.value"
            :data-testid="`guide-provider-${item.value}`"
            @click="emit('select-provider', item.value)"
          >
            <UIcon :name="item.icon" class="size-3.5 shrink-0" aria-hidden="true" />
            <span class="truncate">{{ item.label }}</span>
          </button>
        </div>
      </div>

      <!-- Critical Provider-Specific Callout Pill -->
      <div
        v-if="provider === 'cloudflare' || provider === 'aliyun' || provider === 'dnspod'"
        class="flex items-start gap-2 rounded-lg border border-warning/30 bg-warning/[0.08] px-3 py-2 text-xs text-default dark:bg-warning/[0.12]"
      >
        <UIcon name="i-lucide-alert-triangle" class="mt-0.5 size-3.5 shrink-0 text-warning" aria-hidden="true" />
        <span class="leading-relaxed font-medium text-highlighted">
          {{
            provider === 'cloudflare'
              ? t('subsiteAdmin.domains.guide.cloudflareProxyTip')
              : t('subsiteAdmin.domains.guide.aliyunPrefixTip')
          }}
        </span>
      </div>

      <!-- 3 Numbered Concrete Click Steps -->
      <ol class="space-y-2">
        <li
          v-for="(stepText, idx) in providerSteps"
          :key="idx"
          class="flex items-start gap-2.5 text-xs leading-relaxed text-default"
        >
          <span
            class="mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full bg-primary/12 text-[11px] font-semibold tabular-nums text-primary"
            aria-hidden="true"
          >
            {{ idx + 1 }}
          </span>
          <span class="min-w-0 flex-1 wrap-anywhere">{{ stepText }}</span>
        </li>
      </ol>
    </div>
  </div>

  <!-- Variant B: Collapsible Troubleshooting FAQ Accordion -->
  <div
    v-else
    class="surface-card overflow-hidden"
    data-testid="domain-faq-panel"
  >
    <div class="border-b border-default px-4 py-3.5 sm:px-5">
      <div class="flex items-center gap-2">
        <div class="flex size-7 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary" aria-hidden="true">
          <UIcon name="i-lucide-circle-help" class="size-4" />
        </div>
        <div class="min-w-0">
          <h3 class="text-sm font-semibold text-highlighted">{{ t('subsiteAdmin.domains.faq.title') }}</h3>
          <p class="text-xs text-muted">{{ t('subsiteAdmin.domains.faq.subtitle') }}</p>
        </div>
      </div>
    </div>

    <div class="divide-y divide-default">
      <div v-for="item in faqItems" :key="item.key">
        <button
          type="button"
          class="flex w-full cursor-pointer items-center justify-between gap-3 px-4 py-3.5 text-left transition-colors hover:bg-elevated/50 sm:px-5"
          :aria-expanded="openFaqKey === item.key"
          :data-testid="`domain-faq-item-${item.key}`"
          @click="toggleFaq(item.key)"
        >
          <span class="min-w-0 flex-1 text-xs font-medium leading-relaxed text-highlighted sm:text-sm">
            {{ item.question }}
          </span>
          <UIcon
            :name="openFaqKey === item.key ? 'i-lucide-chevron-up' : 'i-lucide-chevron-down'"
            class="size-4 shrink-0 text-muted transition-transform"
            aria-hidden="true"
          />
        </button>
        <div
          v-if="openFaqKey === item.key"
          class="bg-elevated/35 px-4 pb-3.5 pt-1 text-xs leading-relaxed text-default sm:px-5"
          :data-testid="`domain-faq-answer-${item.key}`"
        >
          {{ item.answer }}
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import UButton from '@/components/teams/Button.vue'
import UIcon from '@/components/teams/Icon.vue'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
type SubsiteDnsProvider='cloudflare'|'aliyun'|'dnspod'|'other'

const props = withDefaults(
  defineProps<{
    variant: 'provider-steps' | 'faq'
    provider?: SubsiteDnsProvider
    host?: string
    target?: string
    defaultExpanded?: boolean
  }>(),
  {
    provider: 'cloudflare',
    host: '@',
    target: '',
    defaultExpanded: true,
  },
)

const emit = defineEmits<{
  'select-provider': [provider: SubsiteDnsProvider]
}>()

const { t } = useI18n()

const expanded = ref(props.defaultExpanded)
const openFaqKey = ref<string | null>('propagation')

const providerOptions = computed(() => [
  { value: 'cloudflare' as const, label: t('subsiteAdmin.domains.providers.cloudflare'), icon: 'i-lucide-cloud' },
  { value: 'aliyun' as const, label: t('subsiteAdmin.domains.providers.aliyun'), icon: 'i-lucide-server' },
  { value: 'dnspod' as const, label: t('subsiteAdmin.domains.providers.dnspod'), icon: 'i-lucide-network' },
  { value: 'other' as const, label: t('subsiteAdmin.domains.providers.other'), icon: 'i-lucide-globe' },
])

const providerSteps = computed(() => {
  const params = {
    host: props.host || '@',
    target: props.target?.trim() || t('subsiteAdmin.domains.cnameTargetFallback'),
  }
  return [
    t(`subsiteAdmin.domains.guide.${props.provider}.step1`, params),
    t(`subsiteAdmin.domains.guide.${props.provider}.step2`, params),
    t(`subsiteAdmin.domains.guide.${props.provider}.step3`, params),
  ]
})

const faqItems = computed(() => [
  {
    key: 'propagation',
    question: t('subsiteAdmin.domains.faq.items.propagation.q'),
    answer: t('subsiteAdmin.domains.faq.items.propagation.a'),
  },
  {
    key: 'cloudflareProxy',
    question: t('subsiteAdmin.domains.faq.items.cloudflareProxy.q'),
    answer: t('subsiteAdmin.domains.faq.items.cloudflareProxy.a'),
  },
  {
    key: 'apexDomain',
    question: t('subsiteAdmin.domains.faq.items.apexDomain.q'),
    answer: t('subsiteAdmin.domains.faq.items.apexDomain.a'),
  },
  {
    key: 'httpsError',
    question: t('subsiteAdmin.domains.faq.items.httpsError.q'),
    answer: t('subsiteAdmin.domains.faq.items.httpsError.a'),
  },
  {
    key: 'autoApprove',
    question: t('subsiteAdmin.domains.faq.items.autoApprove.q'),
    answer: t('subsiteAdmin.domains.faq.items.autoApprove.a'),
  },
])

function toggleFaq(key: string) {
  openFaqKey.value = openFaqKey.value === key ? null : key
}
</script>
