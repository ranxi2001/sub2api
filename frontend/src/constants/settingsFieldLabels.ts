// Shared by the form and search for labels rendered from lists.
export const THEME_FIELD_LABELS = {
  theme_primary: 'admin.settings.siteTheme.primary',
  theme_neutral: 'admin.settings.siteTheme.neutral',
  theme_font: 'admin.settings.siteTheme.font',
  theme_radius: 'admin.settings.siteTheme.radius',
  theme_default_mode: 'admin.settings.siteTheme.mode',
} as const

export const SCHEDULER_WEIGHT_LABELS = {
  openai_advanced_scheduler_lb_top_k: 'admin.settings.openaiExperimentalScheduler.topKLabel',
  openai_advanced_scheduler_weight_priority: 'admin.settings.openaiExperimentalScheduler.priorityWeight',
  openai_advanced_scheduler_weight_load: 'admin.settings.openaiExperimentalScheduler.loadWeight',
  openai_advanced_scheduler_weight_queue: 'admin.settings.openaiExperimentalScheduler.queueWeight',
  openai_advanced_scheduler_weight_error_rate: 'admin.settings.openaiExperimentalScheduler.errorRateWeight',
  openai_advanced_scheduler_weight_ttft: 'admin.settings.openaiExperimentalScheduler.ttftWeight',
  openai_advanced_scheduler_weight_reset: 'admin.settings.openaiExperimentalScheduler.resetWeight',
  openai_advanced_scheduler_weight_quota_headroom: 'admin.settings.openaiExperimentalScheduler.quotaHeadroomWeight',
  openai_advanced_scheduler_weight_upstream_cost: 'admin.settings.openaiExperimentalScheduler.upstreamCostWeight',
  openai_advanced_scheduler_weight_previous_response: 'admin.settings.openaiExperimentalScheduler.previousResponseWeight',
  openai_advanced_scheduler_weight_session_sticky: 'admin.settings.openaiExperimentalScheduler.sessionStickyWeight',
} as const

export const WEBSOCKET_INGRESS_OPTIONS = [
  { mode: 'auto' as const, title: 'admin.settings.openaiWebSocketIngress.modes.auto.title', description: 'admin.settings.openaiWebSocketIngress.modes.auto.description' },
  { mode: 'enabled' as const, title: 'admin.settings.openaiWebSocketIngress.modes.enabled.title', description: 'admin.settings.openaiWebSocketIngress.modes.enabled.description' },
  { mode: 'disabled' as const, title: 'admin.settings.openaiWebSocketIngress.modes.disabled.title', description: 'admin.settings.openaiWebSocketIngress.modes.disabled.description' },
]
