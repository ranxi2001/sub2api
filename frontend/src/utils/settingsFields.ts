import templateFields, { type SettingsField } from 'virtual:settings-fields'
import { SCHEDULER_WEIGHT_LABELS, THEME_FIELD_LABELS, WEBSOCKET_INGRESS_OPTIONS } from '@/constants/settingsFieldLabels'
import { ADMIN_SIDEBAR_ITEMS, SMART_OPS_MENU_ITEMS, USER_SIDEBAR_ITEMS } from '@/constants/smartOpsMenu'
import { emailCodeLimits } from './emailCodeProtection'

// v-for bindings resolve at runtime. Use the same field definitions as the form.
const fields: SettingsField[] = [
  ...templateFields,
  ...emailCodeLimits.map(({ key }) => ({
    tab: 'security', section: 'email-code-protection', id: `emailCodeProtection.${key}`, label: `admin.settings.emailCodeProtection.${key}`
  })),
  ...[...USER_SIDEBAR_ITEMS, ...ADMIN_SIDEBAR_ITEMS, ...SMART_OPS_MENU_ITEMS].map(({ label }) => ({
    tab: 'features', section: 'smart-ops-sidebar', id: label, label
  })),
  ...Object.entries(THEME_FIELD_LABELS).map(([id, label]) => ({
    tab: 'appearance', section: 'site-theme-title', id, label
  })),
  ...Object.entries(SCHEDULER_WEIGHT_LABELS).map(([id, label]) => ({
    tab: 'gateway', section: 'scheduling', id, label
  })),
  ...WEBSOCKET_INGRESS_OPTIONS.map(({ title, description }) => ({
    tab: 'gateway', section: 'openai-websocket-ingress', id: title, label: title, hint: description
  }))
]
export default fields
