export const PAOFU_OPS_MENU_ITEMS = [
  { path: '/admin/suppliers', label: 'supplierPortal.adminTitle' },
  { path: '/admin/supplier-board', label: 'supplierPortal.board' },
  { path: '/admin/supplier-settings', label: 'supplierPortal.settings' },
] as const

export const USER_SIDEBAR_ITEMS = [
  { path: '/connect', label: 'nav.customerConnect' },
  { path: '/video-tasks', label: 'videoTasks.title' },
  { path: '/settings/app-grants', label: 'apps.grants' },
  { path: '/security-records', label: 'securityRecords.title' },
  { path: '/billing', label: 'nav.customerBilling' },
] as const

export const ADMIN_SIDEBAR_ITEMS = [
  { path: '/admin/media-generation', label: 'mediaGeneration.title' },
  { path: '/admin/proxies', label: 'nav.proxies' },
  { path: '/admin/ip-audit', label: 'ipAudit.title' },
  { path: '/admin/redeem', label: 'nav.redeemCodes' },
  { path: '/admin/promo-codes', label: 'nav.promoCodes' },
] as const

export const SMART_OPS_MENU_ITEMS = [
  { path: '/admin/lottery', label: 'lottery.adminTitle' },
  { path: '/admin/auto-config', label: 'autoConfig.title' },
  { path: '/admin/priority-scheduling', label: 'priorityScheduling.title' },
  { path: '/admin/qqbot/overview', label: 'qqbot.title' },
  { path: '/admin/channel-config', label: 'channelConfig.title' },
  { path: '/admin/profit-operations', label: 'profitOps.title' },
  { path: '/admin/account-quality', label: 'qualityOps.title' },
  { path: '/admin/controlled-experiments', label: 'controlledExperiments.title' },
  { path: '/admin/token-guard-v2', label: 'tokenGuardV2.title' },
  { path: '/admin/pelican-tests', label: 'pelicanTests.title' },
  { path: '/admin/group-cache-tests', label: 'admin.groupCacheTest.title' },
  { path: '/admin/request-captures', label: 'admin.requestCapture.title' },
  { path: '/admin/ai-ops', label: 'aiOps.title' },
  { path: '/admin/usage-discount', label: 'usageDiscount.title' },
  { path: '/admin/load-balancer', label: 'loadBalancer.title' },
  { path: '/admin/collaboration', label: 'companySites.adminTitle' },
  { path: '/admin/oauth-apps', label: 'apps.title' },
] as const

// Used only when no visibility preferences are saved; an explicit [] shows all entries.
export const DEFAULT_SMART_OPS_HIDDEN_MENU_ITEMS: readonly string[] = [
  '/admin/lottery',
  '/admin/qqbot/overview',
  '/admin/controlled-experiments',
  '/admin/group-cache-tests',
  '/admin/request-captures',
  '/admin/oauth-apps',
]
