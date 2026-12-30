import fundsLedger from './fundsLedger'
import userRecharges from './userRecharges'
import publicTransit from './publicTransit'
import subsiteAdmin from './subsiteAdmin'
import companySites from './companySites'
import teams from './teams'
import loadBalancer from './loadBalancer'
import videoTasks from './videoTasks'
import connectHub from './connectHub'
import billing from './billing'
import imageUsage from './imageUsage'
import coupon from './coupon'
import qqbot from './qqbot'
import upstreamPools from './upstreamPools'
import matureProviders from './matureProviders'
import autoCredit from './autoCredit'
import accountPerformance from './accountPerformance'
import apiKeyModelPolicy from './apiKeyModelPolicy'
import lottery from './lottery'
import accountTestTiming from './accountTestTiming'
import openaiAuth from './openaiAuth'
import upstreamEntities from './upstreamEntities'
import channelConfig from './channelConfig'
import priceCatalog from './priceCatalog'
import customUpstream from './customUpstream'
import taskPriceMatrix from './taskPriceMatrix'
import taskPrices from './taskPrices'
import mediaGeneration from './mediaGeneration'
import profitOps from './profitOps'
import upstreamOps from './upstreamOps'
import channelOps from './channelOps'
import ipAudit from './ipAudit'
import usageApi from './usageApi'
import connections from './connections'
import securityRecords from './securityRecords'
import siwc from './siwc'
import priorityScheduling from './priorityScheduling'
import qualityOps from './qualityOps'
import controlledExperiments from './controlledExperiments'
import accountOps from './accountOps'
import aiOps from './aiOps'
import aiOpsFoundation from './aiOpsFoundation'
import aiOpsControl from './aiOpsControl'
import openaiRelogin from './openaiRelogin'
import pelicanTests from './pelicanTests'
import modelTrace from './modelTrace'
import tokenGuardV2 from './tokenGuardV2'
import adminAccessKeys from './adminAccessKeys'
import mcp from './mcp'
import landing from './landing'
import common from './common'
import dashboard from './dashboard'
import channelMonitorV2 from './channelMonitorV2'
import channelMonitorV3 from './channelMonitorV3'
import supportTickets from './supportTickets'
import batchImage from './batchImage'
import overview from './admin/overview'
import resources from './admin/resources'
import channels from './admin/channels'
const admin = { ...overview, ...resources, ...channels }
import misc from './misc'

import requestTiming from './requestTiming'
import latencyObservability from './latencyObservability'

import autoConfig from './autoConfig'

import errorInsights from './errorInsights'

export default {
 subsiteAdmin,companySites,
 teams,
  loadBalancer,
  videoTasks,
  connectHub,
  billing,
  errorInsights,
  imageUsage,
  coupon,
  ...qqbot,
  upstreamPools,
  matureProviders,
  apiKeyModelPolicy,
  autoCredit,
 accountPerformance,
	lottery,
  accountTestTiming,
  openaiAuth,
  upstreamEntities,
  usageApi,
  ipAudit,
  connections,
  securityRecords,
  siwc,
  autoConfig,
  priorityScheduling,
  qualityOps,
  channelOps,
  upstreamOps,
  channelConfig,
  priceCatalog,
  customUpstream,
  taskPriceMatrix,
  taskPrices,
  mediaGeneration,
  profitOps,
  userRecharges,
  fundsLedger,
  controlledExperiments,
  usageDiscount: {
    enable: "Enable discounts",
    stop: "Disable discounts",
    publish: "Publish rules",
    on: "Active",
    waiting: "Awaiting daily update",
    unknown: "Status unavailable",
    running: "Live rules v{revision} · {count} rates published today",
    refresh: "Refresh status",
    publishHint: "Save and preview the draft to enable it. Draft edits leave billing unchanged.",
    publishError: "Could not update the status. Refresh to check the current rules.",
    confirmHint: "Top {n} users spending at least USD {minimum} yesterday. First-place margin reduction {cap}%, {curve}, with {count} group overrides. Applies to new eligible requests on confirmation and refreshes daily in Beijing time.",
    stopHint: "New requests will stop receiving automatic discounts. Manual rates and settled bills stay unchanged.",
    liveRate: "Live auto rate",
    published: "Published",
    hasGrant: "Active today",
    simpleMode: "Usage discounts are unavailable in simple mode.",
    algorithm: "Discount curve",
    reciprocal: "Piecewise reciprocal (default)",
    linear: "Piecewise linear",
    saveDraft: "Save global draft",
    draftSaved: "Global draft saved.",
    draftFailed: "Save failed. Your changes are still here. Try again later.",
    reloadDraft: "Reload draft",
    distribution: "Yesterday’s spending distribution",
    topBand: "Around the top {percent}%",
    lowSpend: "Lower spend",
    highSpend: "Higher spend",
    chartLegend: "Bars: payer distribution · Highlight: your band · Line & dots: indicative benefit levels",
    chartAlt: "Your band is {bin} of {total}, from lower to higher spend.",
    viewYesterday: "View yesterday's ranking",
    rankSummary: 'Group #{group} · My rank yesterday: #{rank}',
    siteRankSummary: 'My site-wide rank yesterday: #{rank}',
    rateHint: 'See your group-specific rates on the API Keys page.',
    privateNote: "The simulated view shows only personal rank and the anonymous distribution.",
    privateTitle: 'Simulated user view', view: 'Preview as viewer',
    title: "Usage discounts",
    off: "Disabled",
    scope: "Yesterday’s site-wide usage ranking and each group’s costs determine today’s individual rates.",
    minimum: "Minimum usage cost (USD)",
    top: "Top N",
    cap: "First-place margin reduction (%)",
    loading: "Calculating usage…",
    preview: "Preview yesterday",
    error: "Could not load usage. Try again later.",
    caveat: "For metered resellers. Usage includes charges awaiting payment. The floor is the highest configured cost at or below the group rate. Missing costs block reductions. Verify price cards, reversals and contract terms separately.",
    empty: "No users reached the threshold.",
    rank: "Rank",
    user: "User ID",
    spend: "Site usage cost yesterday",
    discount: "Default reduction",
    manual: "Current custom rate",
    estimate: "Projected rate",
    groupRates: "Rate details",
    groupRate: "Base rate",
    floor: "Cost floor",
    conflict: "The draft has changed. Reload before editing again.",
    invalid: "Check the amount and reduction range.",
    draftError: "Could not load the global draft.",
    rules: "Site-wide rules",
    timezone: "Yesterday · Beijing time",
    curve: "Margin reduction by rank",
    editGroups: "Group overrides and bulk editing",
    overrideCount: "{count} overrides",
    marginHint: "Reductions apply to gross margin. Rates round up to 4 decimals.",
    allGroups: 'All groups',
    spentGroups: 'With usage',
    maintained: 'Unchanged',
    board: "Ranked users",
    start: "Enter a minimum cost and preview yesterday to see rankings and group rates.",
    payers: "Paying users",
    requests: "{count} requests",
    qualified: "Ranked / places",
    share: "{percent}% of all costs",
    benefit: "Users with a lower estimate",
    unchanged: "{count} at current rates",
    overrideNote: "Defaults to {cap}%. Edit one row or select several. Zero disables the reduction. Clear to inherit. Save the global draft when done.",
    retryGroups: "Retry groups",
    searchGroup: "Find group name or ID",
    onlyOverrides: "Overrides only",
    selectResults: "Select matches ({count})",
    selectAll: "Select all groups ({count})",
    chosen: "{count} selected",
    apply: "Apply to selection",
    inherit: "Reset to global",
    clear: "Clear selection",
    custom: "Custom",
    global: "Global",
    noMatches: "No matching records",
    coverage: "Group coverage",
    usage: "Usage ranking",
    drill: "Select a user to see their ranking. Only qualifying users have estimates.",
    group: "Group",
    eligible: "Eligible users",
    existing: "Already discounted",
    improved: "Lower estimate",
    observed: "Lower rate logged yesterday",
    observedHint: "Yesterday’s logged rates may differ from today’s base rate. Current custom rates are manual settings. Projected rates are estimates only.",
    detail: "Actions",
    userRates: "Rates for user #{id}",
    yesterday: "Yesterday’s cost",
    observedRate: "Logged rates",
    reduction: "Group reduction",
    outcome: "Outcome",
    searchUser: "Search user ID",
    noReduction: "No reduction",
    missingCost: "Incomplete costs",
    noFloor: "No usable floor",
    noMargin: "At cost",
    keepManual: "Keep custom rate",
    rounded: "No reduction after rounding",
  },
  accountOps,
  aiOps,
  aiOpsFoundation,
  aiOpsControl,
  openaiRelogin,
  pelicanTests,
  modelTrace,
  tokenGuardV2,
  requestTiming,
  latencyObservability,
  adminAccessKeys,
  mcp,
  apps: {
    adminDescription: 'Manage OAuth apps and user grants, and review requests and costs for each app.',
    accountChanged: 'Your account changed. Reopen the app.',
    group_unavailable: 'Group unavailable. Check your access or subscription.',
    model_unavailable: 'Default model unavailable. Contact your administrator.',
    loading: 'Loading app settings…',
    connecting: 'Connecting to {name}…',
    authorizing: 'Checking authorization…',
    entering: 'Opening {name}…',
    windowHint: 'This app opens in a new window.',
    reloadPage: 'Reload',
    app_not_found: 'App not found. Check the menu client ID.',
    embedError: 'Check the app’s embedding settings and allowed parent origins.',
    startupFailed: 'The app could not start. Reload or open it in a new window.',
    launchTimeout: 'The app did not respond. Reload or open it in a new window.',
    requestError: 'The app request failed. Check your connection and try again.',
    app_disabled: 'This app is disabled.',
    invalid_scope: 'Requested permissions do not match the app configuration.',
    title: 'OAuth apps', grants: 'Authorized apps', authorize: 'Authorize', managed: 'App managed', open: 'Open in a new window',
    error: 'Check the app configuration or restart authorization.', cost: 'This creates or reuses a dedicated key. Model calls will be billed to:',
    wallet: 'Wallet', subscription: 'Subscription', quota: 'Spending cap (USD)', unlimited: 'Unlimited', revoke: 'Revoke access',
    create: 'Create app', rotate: 'Rotate secret', once: 'This client secret is shown only once. Store it on the app server.', empty: 'No entries yet',
    confirm: 'Confirm this action?', change: 'Changes beyond the name, description, icon or default model require reauthorization.', calls: 'Requests', spend: 'Spend (USD)', last: 'Last used', user: 'User',
    name: 'Name', icon: 'Icon', description: 'Purpose', launch_url: 'Launch URL', redirect_uris: 'Redirect URIs (one per line)',
    allowed_parent_origins: 'Parent origins (one per line)', allowed_models: 'Allowed models (one per line, blank inherits group)',
    edit: 'Edit app', group_id: 'Billing group', default_model: 'Default model', auto_create_key: 'Create a dedicated key automatically', active: 'Enable', disabled: 'Disable',
    iframe: 'Embedded', window: 'New window', auto: 'Auto-approve first-party app', manual: 'Confirm first use', allowed: 'Allowed', required: 'Required', permission: 'Permission',
    section_identity: 'Integration', section_access: 'Models & billing', optional: 'Optional', off: 'Off',
    generate: 'Generate', configureModels: 'Configure group and models',
    loginOnly: 'Sign-in alone needs no group, model or dedicated key. Allow offline access to keep users signed in.',
    icon_modes: { icons: 'Built-in', upload: 'Upload', url: 'Image URL' },
    chooseIcon: 'Choose icon', iconSafe: 'Changing or removing only the icon preserves existing authorizations.',
    iconGroups: { ai: 'AI and creativity', chat: 'Communication', office: 'Productivity and data', dev: 'Development and security', general: 'General' },
    dropIcon: 'Click, drop or paste an image', iconLinkHelp: 'Use a public HTTPS image. Keep credentials and private information out of the URL.',
    invalidIconURL: 'Enter a valid HTTPS image URL without credentials or a fragment.',
    searchIcons: 'Search icons', iconColor: 'Icon background color', iconUploadHelp: 'PNG, JPG and WebP up to 2 MB. Images are resized and converted to WebP.', iconUploadInvalid: 'The image could not be read or uses an unsupported format. Choose PNG, JPG or WebP.',
    iconUrlPlaceholder: 'https://example.com/icon.png', applyIconUrl: 'Use icon', iconLoadFailed: 'The image cannot be displayed. A default icon is shown.',
    client_id_placeholder: 'e.g. my_editor', client_id_help: 'Use 1 to 64 letters, digits, underscores or hyphens for the client ID.',
    name_placeholder: 'e.g. Smart Editor', icon_placeholder: 'https://app.example.com/icon.png', launch_placeholder: 'https://app.example.com', description_placeholder: 'What will the app use this access for?',
    invalidName: 'Enter an app name of 1 to 72 characters.', invalidLaunch: 'Enter an HTTPS launch URL without a query, wildcard or fragment.',
    redirect_uris_help: 'Activation requires an HTTPS callback URL without a query, wildcard or fragment.',
    allowed_parent_origins_help: 'Use an HTTPS origin distinct from the app, without a path or trailing slash.',
    sameOrigin: 'Embedded callbacks must share the HTTPS launch origin and have no query, wildcard or fragment.', useSite: 'Add current site',
    allowed_models_help: 'Leave blank to inherit group access or restrict access to listed models.',
    display_mode: 'Launch mode', consent_mode: 'Consent', consent_help: 'Automatic approval skips user confirmation. Only use it for trusted first-party apps.',
    retention: 'Requests and spend cover retained request logs from the last 7 days. Log cleanup does not reset quota usage.',
    modelPreference: 'Optional initial channel preference. It does not restrict sign-in or model access.',
    default_model_placeholder: 'Select or enter a model ID', quota_help: 'Applies to each dedicated key. Set to 0 for unlimited spending.',
    auto_create_key_help: 'Create or reuse a dedicated key per user. Requests are billed to that user.',
    keyWarning: 'Users without a dedicated key cannot authorize model calls.', invalidQuota: 'Enter a spending cap of zero or more.',
    noGroup: 'No group', chooseGroup: 'Select a group for model access.', retryGroups: 'Failed to load groups. Retry',
    invalidModel: 'Enter a default model. Any allowlist must include it and cannot contain wildcards.',
    scope_help: 'Apps can request optional permissions as needed and must request required permissions every time.',
    scope_required: 'Allow at least one permission before activation.', parent_origin_required: 'Embedded apps need at least one allowed parent origin.',
    channelRequirements: 'For channel keys, disable OAuth model listing and invocation, enable key creation and leave the app model list empty.',
    scopes: { profile: 'Read ID and name', email: 'Read email', 'balance:read': 'Read balance or subscription', 'usage:read': 'Read app spend', 'models:read': 'List models', 'channel:read': 'Receive and store a long-lived API key for all permitted group models. Usage is billed until app access is revoked.', 'inference:invoke': 'Run models', offline_access: 'Refresh access offline' }
  },
  ...landing, ...publicTransit,
  ...common,
  ...dashboard,
  ...channelMonitorV2,
  ...channelMonitorV3,
  ...supportTickets,
  ...batchImage,
  admin,
  ...misc,
}
