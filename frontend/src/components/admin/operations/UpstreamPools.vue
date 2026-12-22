<template>
  <details
    :class="inDialog ? '' : 'card p-4'"
    ref="panel"
    data-testid="upstream-pools"
    :open="inDialog || !!route?.query?.account_id || !!route?.query?.pool_id"
    @toggle="onToggle">
    <summary :class="inDialog ? 'hidden' : 'cursor-pointer font-semibold'">{{ t('upstreamPools.upstreamAccountsAndSharedConcurrency') }}
      <UpstreamPoolNotice v-if="userId" :user-id="userId" />
    </summary>
    <div class="mt-4 space-y-4">
      <UpstreamPoolNotice v-if="inDialog && userId" :user-id="userId" />
      <p class="text-sm text-gray-500">{{ t('upstreamPools.explicitlyBindLinesSharingOne') }}</p>
      <div class="flex gap-2">
        <button class="btn btn-secondary" :disabled="busy" @click="load">{{ t('upstreamPools.refresh') }}</button>
        <button class="btn btn-primary" :disabled="busy" @click="create">{{ t('upstreamPools.newUpstreamAccount') }}</button>
      </div>
      <p v-if="error" role="alert" class="text-red-600">{{ error }}</p>
      <p v-if="notice" role="status" class="text-green-600">{{ notice }}</p>
      <div v-for="pool in filteredPools" :key="pool.id" class="rounded border p-3 dark:border-dark-700">
        <div class="flex flex-wrap items-center gap-3">
          <strong>{{ pool.name }} #{{ pool.id }}</strong>
          <span>{{ pool.kind }} · {{ pool.base_url }}</span>
          <span>{{ t('upstreamPools.parentUsage') }}: {{ pool.in_use ?? '—' }} / {{ pool.concurrency }}</span>
          <span>{{ pool.cost_first ? t('upstreamPools.costFirst') : '—' }}</span>
          <button class="btn btn-secondary" :disabled="busy" @click="edit(pool)">{{ t('upstreamPools.edit') }}</button>
          <button class="btn btn-secondary" :disabled="busy" @click="sync(pool.id)">{{ t('upstreamPools.syncPricing') }}</button>
        </div>
        <div class="mt-4 grid gap-3 lg:grid-cols-2">
          <article v-for="line in visibleLines(pool)" :key="line.account_id" class="min-w-0 rounded-lg border border-gray-200 p-4 text-sm dark:border-dark-700">
            <header class="flex flex-wrap items-center justify-between gap-2"><strong>{{ line.name }} <span class="text-gray-500">#{{ line.account_id }}</span></strong><span>{{ line.platform }} · {{ line.health?.isolated ? t('upstreamPools.isolated') : line.health?.status || '—' }}</span></header>
            <dl class="mt-3 grid gap-2 sm:grid-cols-2">
              <div><dt class="text-gray-500">{{ t('upstreamPools.remoteGroupHint') }}</dt><dd>{{ line.remote_group || '—' }} <span v-if="line.remote_id">#{{ line.remote_id }}</span> <span v-if="line.default_group">{{ t('upstreamPools.defaultGroup') }}</span></dd></div>
              <div><dt class="text-gray-500">{{ t('upstreamPools.channelConfig') }}</dt><dd>{{ channelBindings[line.account_id]?.channel?.name || '—' }}</dd></div>
              <div><dt class="text-gray-500">{{ t('upstreamPools.localGroups') }}</dt><dd>{{ groupNames(line.group_ids) }}</dd></div>
              <div><dt class="text-gray-500">{{ t('upstreamPools.remoteDescription') }}</dt><dd class="break-words">{{ line.remote_description || '—' }}</dd></div>
              <div><dt class="text-gray-500">{{ t('upstreamPools.lineConcurrency') }}</dt><dd>{{ line.in_use ?? '—' }} / {{ line.concurrency }}</dd></div>
              <div><dt class="text-gray-500">{{ t('upstreamPools.observedRate') }}</dt><dd>{{ line.observed_rate ?? '—' }} · {{ line.sync_status || '—' }}</dd>
                <dd v-if="line.rate_source" class="break-words text-xs">{{ line.rate_source }} · {{ line.rate_at }}</dd>
              </div>
              <div><dt class="text-gray-500">{{ t('upstreamPools.todayRequests') }}</dt><dd>{{ line.health?.requests_today ?? '—' }}</dd></div>
              <div><dt class="text-gray-500">{{ t('upstreamPools.checkedAt') }}</dt><dd>{{ line.health?.checked_at || '—' }}</dd></div>
              <div><dt class="text-gray-500">{{ t('upstreamPools.nextCheck') }}</dt><dd>{{ line.health?.next_at || '—' }}</dd></div>
              <div><dt class="text-gray-500">{{ t('upstreamPools.healthFailures') }}</dt><dd>{{ line.health?.failures ?? '—' }} / {{ line.health?.passes ?? '—' }}</dd></div>
              <div><dt class="text-gray-500">{{ t('upstreamPools.traceResult') }}</dt><dd>{{ line.health?.trace || '—' }}</dd></div>
            </dl>
            <p v-if="line.health?.detail" class="mt-2 break-words text-gray-500">{{ line.health.detail }}</p>
            <p v-for="g in line.observed_groups" :key="g.id" class="break-words">{{ g.name }} #{{ g.id }} · {{ g.platform }} · {{ g.status }} · ×{{ g.rate }}</p>
            <details v-if="line.observed_models?.length" class="mt-2">
              <summary class="cursor-pointer">{{ t('upstreamPools.advertisedModels') }} ({{ line.observed_models.length }})</summary>
              <p class="break-words text-gray-500">{{ line.observed_models.join(', ') }}</p>
            </details>
            <details v-if="line.health?.history?.length" class="mt-2"><summary class="cursor-pointer">{{ t('upstreamPools.healthHistory') }}</summary><p v-for="entry in line.health.history" :key="entry.at + entry.status">{{ entry.at }} · {{ entry.status }} · {{ entry.detail }}</p></details>
            <details v-if="line.sync_history?.length" class="mt-2"><summary class="cursor-pointer">{{ t('upstreamPools.syncHistory') }}</summary><p v-for="entry in line.sync_history" :key="entry.at">{{ entry.at }} · {{ entry.status }} · {{ entry.detail }}</p></details>
            <div class="mt-3 flex flex-wrap gap-3">
              <RouterLink v-if="route?.path !== '/admin/channel-config'" class="text-primary-600" :to="{ path: '/admin/channel-config', query: { panel: 'accounts', channel_id: String(channelBindings[line.account_id]?.channel_id || 0), account_id: String(line.account_id), pool_id: String(pool.id) } }">{{ t('upstreamPools.channelConfig') }}</RouterLink>
              <RouterLink class="text-primary-600" :to="{ path: '/admin/account-quality', query: { channel_id: String(channelBindings[line.account_id]?.channel_id || 0), account_id: String(line.account_id), pool_id: String(pool.id) } }">{{ t('upstreamPools.qualityOperations') }}</RouterLink><button
              v-if="line.platform === 'openai' && line.can_probe !== false"
              type="button"
              class="text-primary-600"
              :disabled="busy"
              @click="check(pool.id, line.account_id, 'probe')">{{ t('upstreamPools.runComparisonPaid') }}</button><button
                v-if="(line.platform === 'openai' || line.platform === 'anthropic') && line.can_trace !== false"
                type="button"
                class="text-primary-600"
                :disabled="busy"
                @click="check(pool.id, line.account_id, 'trace')">{{ t('upstreamPools.runFingerprintPaid') }}</button><button
                  v-if="line.health?.isolated"
                  type="button"
                  class="text-primary-600"
                  :disabled="busy"
                  @click="check(pool.id, line.account_id, 'release')">{{ t('upstreamPools.releaseRuleIsolation') }}</button></div>
            <p v-if="line.platform !== 'openai'" class="mt-2 text-xs text-gray-500">{{ t('upstreamPools.qualityActionUnsupported') }}</p>
          </article>
        </div>
        <div class="mt-3 flex flex-wrap gap-2">
          <input
            v-model.number="previewGroup"
            type="number"
            min="1"
            class="input w-28"
            :placeholder="t('upstreamPools.groupId')" />
          <input v-model="previewModel" class="input w-40" placeholder="Model" />
          <select v-model="previewEndpoint" class="input w-44">
            <option value="/v1/responses">Responses</option>
            <option value="/v1/chat/completions">Chat Completions</option>
          </select>
          <input v-model="previewEffort" class="input w-32" placeholder="Effort" />
          <label class="text-xs">{{ t('upstreamPools.inputTokens') }}<input v-model.number="previewInputTokens" data-testid="preview-input-tokens" type="number" min="0" step="1" class="input block w-32" /></label>
          <label class="text-xs">{{ t('upstreamPools.outputTokens') }}<input v-model.number="previewOutputTokens" data-testid="preview-output-tokens" type="number" min="0" step="1" class="input block w-32" /></label>
          <button class="btn btn-secondary" :disabled="busy || !previewGroup" @click="preview(pool.id)">{{ t('upstreamPools.configurationPreview') }}</button>
        </div>
        <p v-if="previewPool === pool.id" class="text-xs text-gray-500">{{ t('upstreamPools.configurationPreviewOnlyNotA') }}</p>
        <p v-if="previewPool === pool.id && previewItems.filter(item => item.eligible).length < 2" class="text-amber-700">{{ t('upstreamPools.backupWarning') }}</p>
        <ul v-if="previewPool === pool.id" class="text-sm">
          <li v-for="item in previewItems" :key="item.account_id">#{{ item.account_id }} {{ item.name }} · {{ item.eligible ? t('upstreamPools.eligible') : t('upstreamPools.excluded') }} · {{ item.reason }} · {{ item.cost ?? '—' }} {{ item.evidence?.cost_unit || '—' }}
            <span v-if="item.evidence" class="block text-gray-500">
              {{ item.evidence.model }} · {{ item.evidence.effort || '—' }} · {{ item.evidence.cost_source }}
              · {{ t('upstreamPools.successSamples') }} {{ item.evidence.successes }}/{{ item.evidence.samples }}
              · TTFT {{ item.evidence.mean_ttft_ms?.toFixed(0) ?? '—' }} ms
              · TPS {{ item.evidence.mean_tps?.toFixed(1) ?? '—' }}
              · {{ t('upstreamPools.upstreamProtocol') }} {{ item.evidence.upstream_protocol || '—' }}
              · {{ t('upstreamPools.estimatedTokens') }} {{ item.evidence.estimated_input_tokens ?? '—' }} / {{ item.evidence.estimated_output_tokens ?? '—' }}
            </span>
          </li>
        </ul>
      </div>
      <form v-if="draft" class="space-y-3 rounded border p-4 dark:border-dark-700" @submit.prevent="save">
        <div class="grid gap-3 md:grid-cols-2">
          <label>{{ t('upstreamPools.name') }}<input v-model.trim="draft.name" class="input w-full" required />
          </label>
          <label>{{ t('upstreamPools.type') }}<select v-model="draft.kind" class="input w-full" :disabled="!!draft.id">
            <option value="sub2api">Sub2API</option>
            <option value="new_api">New API</option>
          </select>
          </label>
          <label>{{ t('upstreamPools.baseUrl') }}<input
            v-model.trim="draft.base_url"
            class="input w-full"
            :readonly="!!draft.id"
            type="url"
            required />
          </label>
          <label>{{ t('upstreamPools.totalConcurrency') }}<input
            v-model.number="draft.concurrency"
            class="input w-full"
            type="number"
            min="1"
            required />
          </label>
          <label>{{ t('upstreamPools.providerConnection') }}<select
            v-model.number="draft.provider_id"
            class="input w-full"
            :disabled="!!draft.id"
            @change="selectProvider">
            <option :value="undefined">—</option>
            <option v-for="provider in providers" :key="provider.id" :value="provider.id">{{ provider.name }} · {{ provider.site_type }}</option>
          </select>
            <button type="button" class="text-primary-600" @click="loadProviders">{{ t('upstreamPools.loadProviders') }}</button>
          </label>
          <label>
            <input v-model="draft.auto_sync" type="checkbox" /> {{ t('upstreamPools.automaticSync') }}</label>
          <label>
            <input v-model="draft.cost_first" type="checkbox" /> {{ t('upstreamPools.costFirst') }}</label>
          <label class="block">{{ t('upstreamPools.initialChannel') }}
            <select v-model="draft.upstream_channel_id" class="input w-full" @change="draft.confirm_upstream_channel_binding = false">
              <option :value="0">—</option>
              <option v-for="channel in channelOptions" :key="channel.id" :value="channel.id">{{ channel.name }} · #{{ channel.id }}</option>
            </select>
          </label>
          <label v-if="draft.upstream_channel_id" class="text-sm">
            <input v-model="draft.confirm_upstream_channel_binding" type="checkbox" required /> {{ t('upstreamPools.initialChannelConfirm') }}
          </label>
          <label class="text-sm md:col-span-2">
            <input v-model="draft.use_group_rate" type="checkbox" /> {{ t('upstreamPools.useGroupRate') }}</label>
        </div>
        <section class="space-y-3 rounded border p-3 dark:border-dark-700" data-testid="scheduling-settings">
          <h3 class="font-semibold">{{ t('upstreamPools.schedulingTitle') }}</h3>
          <label class="block"><input type="checkbox" :checked="!!draft.scheduling" @change="toggleScheduling" /> {{ t('upstreamPools.schedulingEnable') }}</label>
          <p class="text-xs text-gray-500">{{ t('upstreamPools.schedulingHint') }}</p>
          <div v-if="draft.scheduling" class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <label>{{ t('upstreamPools.windowMinutes') }}<input v-model.number="draft.scheduling.window_minutes" data-testid="window-minutes" type="number" min="1" max="60" step="1" required class="input w-full" /></label>
            <label>{{ t('upstreamPools.minSamples') }}<input v-model.number="draft.scheduling.min_samples" type="number" min="1" max="1000000" step="1" required class="input w-full" /></label>
            <label>{{ t('upstreamPools.minSuccess') }}<input v-model.number="draft.scheduling.min_success_percent" type="number" min="0" max="100" step="any" required class="input w-full" /></label>
            <label>{{ t('upstreamPools.maxTtft') }}<input v-model.number="draft.scheduling.max_ttft_ms" type="number" min="0" max="3600000" step="1" required class="input w-full" /><small class="text-gray-500">{{ t('upstreamPools.ttftDisabled') }}</small></label>
            <label>{{ t('upstreamPools.expectedOutput') }}<input v-model.number="draft.scheduling.expected_output_tokens" type="number" min="1" max="10000000" step="1" required class="input w-full" /></label>
            <label>{{ t('upstreamPools.quoteTtl') }}<input v-model.number="draft.scheduling.quote_ttl_minutes" type="number" min="1" max="1440" step="1" required class="input w-full" /></label>
          </div>
        </section>
        <div class="rounded border p-3">
          <p class="text-sm">{{ t('upstreamPools.bulkRulesApplyTheFirst') }}</p>
          <input v-model="bulkRemote" class="input" :placeholder="t('upstreamPools.remoteGroupEmptyForAll')" />
          <input
            v-model.number="bulkGroup"
            type="number"
            min="0"
            class="input"
            :placeholder="t('upstreamPools.localGroupId0For')" />
          <button type="button" class="btn btn-secondary" @click="applyRule">{{ t('upstreamPools.applyRuleToMatchingLines') }}</button>
        </div>
        <div v-for="(line, index) in draft.lines" :key="index" class="space-y-2 rounded border p-3 dark:border-dark-700">
          <div class="grid gap-2 md:grid-cols-3">
            <label>{{ t('upstreamPools.existingAccountId0For') }}<input
              :value="line.account_id"
              :readonly="!!line.account_id"
              @change="setAccountId(line, $event)"
              type="number"
              min="0"
              class="input w-full" />
            </label>
            <label>{{ t('upstreamPools.name') }}<input v-model="line.name" class="input w-full" :readonly="!!line.account_id" />
            </label>
            <label>{{ t('upstreamPools.platform') }}<select v-model="line.platform" class="input w-full" :disabled="!!line.account_id">
              <option value="openai">OpenAI</option>
              <option value="anthropic">Anthropic</option>
              <option value="gateway">Gateway</option>
            </select>
            </label>
            <label>{{ t('upstreamPools.remoteGroupHint') }}<input v-model="line.remote_group" class="input w-full" />
            </label>
            <label>{{ t('upstreamPools.lineConcurrency') }}<input
              v-model.number="line.concurrency"
              :readonly="!!line.account_id"
              type="number"
              min="1"
              class="input w-full" />
            </label>
            <label>{{ t('upstreamPools.localGroupIdsCommaSeparated') }}<input
              :value="(line.group_ids || []).join(',')"
              :readonly="!!line.account_id"
              class="input w-full"
              @change="setGroups(line, $event)" />
            </label>
            <label v-if="!line.account_id">Key<input
              v-model="line.api_key"
              type="password"
              autocomplete="off"
              class="input w-full" />
            </label>
            <label v-if="!line.account_id">{{ t('upstreamPools.orProviderKeyId') }}<select v-model="line.provider_key_id" class="input w-full" @change="fillProviderLine(line)">
              <option value="">—</option>
              <option
                v-for="key in providerKeys"
                :key="key.id"
                :value="key.id"
                :disabled="!key.available">{{ key.name }} · {{ key.group_name }}</option>
            </select>
            </label>
            <label v-if="!line.account_id && line.platform !== 'gateway'">{{ t('upstreamPools.initialModels') }}
              <input :value="(line.initial_models || []).join(', ')" class="input w-full" placeholder="gpt-6.3-astra, gpt-6-luna" @change="setInitialModels(line, $event)" />
            </label>
            <label>{{ t('upstreamPools.modelCostsJsonEmptyIf') }}<input v-model="costInputs[index]" class="input w-full" placeholder='{"model":0.2}' />
            </label>
          </div>
          <section v-if="line.platform === 'openai'" class="space-y-3 rounded-lg border p-3 dark:border-dark-700" :data-testid="`model-routes-${index}`">
            <h4 class="font-semibold">{{ t('upstreamPools.modelRoutes') }}</h4>
            <p class="text-xs text-gray-500">{{ t('upstreamPools.modelRoutesHint') }}</p>
            <div v-for="(modelRoute, routeIndex) in line.model_routes || []" :key="routeIndex" class="grid gap-2 rounded border p-3 sm:grid-cols-2 lg:grid-cols-3">
              <label>{{ t('upstreamPools.upstreamModel') }}<input v-model.trim="modelRoute.model" data-testid="route-model" required class="input w-full" /></label>
              <label>{{ t('upstreamPools.upstreamProtocol') }}<select v-model="modelRoute.protocol" data-testid="route-protocol" class="input w-full"><option value="inherit">{{ t('upstreamPools.inherit') }}</option><option value="responses">Responses</option><option value="chat_completions">Chat Completions</option></select></label>
              <label>{{ t('upstreamPools.pricingMethod') }}<select v-model="modelRoute.pricing" data-testid="route-pricing" class="input w-full" @change="resetRoutePrices(modelRoute)"><option value="inherit">{{ t('upstreamPools.inherit') }}</option><option value="per_request">{{ t('upstreamPools.perRequest') }}</option><option value="per_token">{{ t('upstreamPools.perToken') }}</option></select></label>
              <label v-if="modelRoute.pricing !== 'inherit'">{{ t('upstreamPools.currency') }}<select v-model="modelRoute.currency" data-testid="route-currency" class="input w-full"><option value="USD">USD</option><option value="CNY">CNY</option></select></label>
              <label v-if="modelRoute.pricing === 'per_request'">{{ t('upstreamPools.pricePerRequest') }}<input v-model.number="modelRoute.per_request" data-testid="route-per-request" type="number" min="0.000000001" step="any" required class="input w-full" /></label>
              <template v-if="modelRoute.pricing === 'per_token'"><label>{{ t('upstreamPools.inputPrice') }}<input v-model.number="modelRoute.input_per_million" data-testid="route-input-price" type="number" min="0" step="any" required class="input w-full" /></label><label>{{ t('upstreamPools.outputPrice') }}<input v-model.number="modelRoute.output_per_million" data-testid="route-output-price" type="number" min="0" step="any" required class="input w-full" /></label></template>
              <button type="button" class="text-left text-red-600" @click="line.model_routes?.splice(routeIndex, 1)">{{ t('upstreamPools.removeModelRoute') }}</button>
            </div>
            <button type="button" class="btn btn-secondary" @click="addModelRoute(line)">{{ t('upstreamPools.addModelRoute') }}</button>
          </section>
          <p class="text-xs text-amber-700">{{ t('upstreamPools.gatewayAccountsCurrentlyDoNot') }}</p>
          <div v-if="line.observed_rate != null" class="text-xs">
            <span>{{ t('upstreamPools.observedQuote') }}: {{ line.observed_rate }}</span>
            <input v-model.trim="copyModels[index]" class="input" :placeholder="t('upstreamPools.targetModel')" />
            <button
              type="button"
              class="btn btn-secondary"
              :disabled="!copyModels[index]"
              @click="copyQuote(line, index)">{{ t('upstreamPools.copyToModelCost') }}</button>
            <p>{{ t('upstreamPools.checkTheUnitAndBilling') }}</p>
          </div>
          <details v-if="line.platform !== 'gateway'">
            <summary class="cursor-pointer">{{ t('upstreamPools.qualityRule') }}</summary>
            <p class="text-xs text-gray-500">{{ t('upstreamPools.enabledControlsScheduledPersistentChecks') }}</p>
            <div v-if="line.rule" class="mt-2 grid gap-2 md:grid-cols-3">
              <label>
                <input v-model="line.rule.enabled" :disabled="line.platform !== 'openai' && !line.rule.enabled" type="checkbox" /> {{ t('upstreamPools.enabled') }}</label>
              <label>{{ t('upstreamPools.mode') }}<select v-model="line.rule.mode" :disabled="line.platform !== 'openai'" class="input w-full">
                <option value="observe">{{ t('upstreamPools.observe') }}</option>
                <option value="persistent">Persistent</option>
                <option value="model">{{ t('upstreamPools.model') }}</option>
              </select>
              </label>
              <label>Model<input v-model="line.rule.model" data-testid="pool-rule-model" class="input w-full" />
              </label>
              <label>{{ t('upstreamPools.controlEffort') }}<select v-model="line.rule.control_effort" class="input w-full" data-testid="pool-control-effort"><option v-for="effort in probeEfforts" :key="effort" :value="effort">{{ effort }}</option></select></label>
              <label>{{ t('upstreamPools.targetEffort') }}<select v-model="line.rule.target_effort" class="input w-full" data-testid="pool-target-effort"><option v-for="effort in probeEfforts" :key="effort" :value="effort">{{ effort }}</option></select></label>
              <p class="text-xs text-gray-500 md:col-span-3">{{ t('upstreamPools.effortIsolationHint') }}</p>
              <label>{{ t('upstreamPools.localGroupIdsCommaSeparated2') }}<input :value="(line.rule.group_ids || []).join(',')" class="input w-full" @change="setRuleGroups(line.rule, $event)" />
              </label>
              <label v-for="field in ruleFields" :key="field.key">{{ t(`upstreamPools.rule.${field.key}`) }}<input
                v-model.number="line.rule[field.key]"
                type="number"
                min="1"
                class="input w-full" />
              </label>
              <label>
                <input v-model="line.rule.trace_enabled" type="checkbox" /> {{ t('upstreamPools.fingerprintObservation') }}</label>
              <label>{{ t('upstreamPools.fingerprintModel') }}<input v-model="line.rule.trace_model" class="input w-full" />
              </label>
            </div>
            <button
              v-else
              type="button"
              class="btn btn-secondary"
              @click="line.rule = defaultRule()">{{ t('upstreamPools.configureRule') }}</button>
            <p class="text-xs text-gray-500">{{ t('upstreamPools.fingerprintResultsAreObservationalOnly') }}</p>
          </details>
          <p v-if="line.account_id" class="text-xs text-gray-500">{{ t('upstreamPools.existingAccountNamePlatformGroups') }}</p>
          <button type="button" class="text-red-600" @click="draft.lines.splice(index, 1); costInputs.splice(index, 1); copyModels.splice(index, 1)">{{ t('upstreamPools.removeLine') }}</button>
        </div>
        <section class="rounded border p-3 text-sm">
          <p>{{ t('upstreamPools.inspectHint') }}</p>
          <button
            type="button"
            class="btn btn-secondary"
            :disabled="busy || duplicateDraft"
            @click="inspectDraft">{{ t('upstreamPools.inspect') }}</button>
          <p v-if="inspection.length && inspectionStale" role="status">{{ t('upstreamPools.inspectStale') }}</p>
          <ul v-if="!inspectionStale"><li v-for="item in inspection" :key="item.index"><label><input v-model="excluded" type="checkbox" :value="item.index" /> {{ t('upstreamPools.exclude') }}</label> #{{ item.index + 1 }} · {{ item.status }} · {{ item.detail }} · {{ draft.lines[item.index]?.remote_group || '—' }} → {{ item.remote_group || '—' }} · {{ draft.lines[item.index]?.observed_rate ?? '—' }} → {{ item.observed_rate ?? '—' }} · {{ (draft.lines[item.index]?.observed_models || []).join(', ') || '—' }} → {{ (item.observed_models || []).join(', ') || '—' }}</li></ul>
          <button
            v-if="!inspectionStale && inspection.some(item => item.observed_models?.length && !draft?.lines[item.index]?.account_id)"
            type="button"
            class="btn btn-secondary"
            @click="applyInspectedModels">{{ t('upstreamPools.acceptInitialModels') }}</button>
          <button
            v-if="excluded.length && !inspectionStale"
            type="button"
            class="btn btn-secondary"
            @click="removeExcluded">{{ t('upstreamPools.applyExclusions') }}</button>
          <p>{{ t('upstreamPools.callsEstimate') }}: {{ estimatedCalls }}</p><p>{{ t('upstreamPools.costUnknown') }}</p>
        </section>
        <section class="rounded border p-3 text-sm" data-testid="pool-draft-preview">
          <h3 class="font-semibold">{{ t('upstreamPools.draftPreview') }}</h3>
          <p>{{ t('upstreamPools.newCount') }}: {{ draft.lines.filter(line => !line.account_id).length }} · {{ t('upstreamPools.linkCount') }}: {{ draft.lines.filter(line => line.account_id).length }}</p>
          <ul><li v-for="(line, index) in draft.lines" :key="index">{{ line.account_id ? `#${line.account_id}` : line.api_key ? `••••${line.api_key.slice(-4)}` : line.provider_key_id || '—' }} · {{ line.name || '—' }} · {{ line.remote_group || '—' }}</li></ul>
          <p v-if="duplicateDraft" role="alert" class="text-red-600">{{ t('upstreamPools.duplicateWarning') }}</p>
        </section>
        <label v-if="localGroups.length" class="block">{{ t('upstreamPools.batchGroups') }}
          <select v-model="defaultGroupIds" multiple class="input w-full">
            <option v-for="group in localGroups" :key="group.id" :value="group.id">{{ group.name }} · #{{ group.id }}</option>
          </select>
        </label>
        <button v-if="providerKeys.length" class="btn btn-secondary" type="button" @click="addProviderLines">{{ t('upstreamPools.allProviderKeys') }}</button>
        <label class="block">{{ t('upstreamPools.addKeysInBulkOne') }}<textarea
          v-model="bulkKeys"
          class="input w-full"
          rows="3"
          autocomplete="off" />
        </label>
        <button type="button" class="btn btn-secondary" @click="addBulk">{{ t('upstreamPools.addToDraftLines') }}</button>
        <button type="button" class="btn btn-secondary" @click="addLine">{{ t('upstreamPools.addLine') }}</button>
        <div class="flex gap-2">
          <button class="btn btn-primary" :disabled="busy || duplicateDraft || (!!draft.upstream_channel_id && !draft.confirm_upstream_channel_binding)">{{ t('upstreamPools.save') }}</button>
          <button type="button" class="btn btn-secondary" @click="cancelDraft">{{ t('upstreamPools.cancel') }}</button>
        </div>
      </form>
    </div>
  </details>
</template>
<script setup lang="ts">
import { ref, computed, nextTick } from 'vue';
import { useI18n } from 'vue-i18n';
import { useRoute } from 'vue-router';
import UpstreamPoolNotice from '@/components/account/UpstreamPoolNotice.vue'
defineProps<{ userId?: number | null; inDialog?: boolean }>()
import type { ChannelBinding, UpstreamChannel } from '@/api/admin/upstreamChannels'
async function client() { return (await import('@/api/client')).apiClient; }
interface Rule {
    enabled: boolean;
    group_ids: number[];
    model: string;
    control_effort: string;
    target_effort: string;
    mode: 'observe' | 'persistent' | 'model';
    interval_minutes: number;
    rest_minutes: number;
    failures: number;
    passes: number;
    daily_limit: number;
    trace_enabled: boolean;
    trace_model: string;
    trace_interval_minutes: number;
}
interface Health {
    trace?: string; checked_at?: string; next_at?: string; requests_today?: number; failures?: number; passes?: number;
    history?: {at: string; status: string; detail: string}[];
    status: string;
    detail: string;
    isolated: boolean;
}
interface Scheduling { window_minutes: number; min_samples: number; min_success_percent: number; max_ttft_ms: number; expected_output_tokens: number; quote_ttl_minutes: number }
interface ModelRoute { model: string; protocol: 'inherit' | 'responses' | 'chat_completions'; pricing: 'inherit' | 'per_request' | 'per_token'; currency: 'USD' | 'CNY'; per_request?: number; input_per_million?: number; output_per_million?: number }
interface Line {
    model_routes?: ModelRoute[];
    can_probe?: boolean;
    can_trace?: boolean;
    remote_id?: string;
    rate_at?: string;
    rate_source?: string;
    default_group?: boolean;
    observed_groups?: { id:number; name:string; platform:string; status:string; rate:number }[];
    remote_description?: string;
    observed_rate?: number;
    observed_models?: string[];
    initial_models?: string[];
    sync_history?: {
        at: string;
        status: string;
        detail: string;
    }[];
    rule?: Rule;
    health?: Health;
    account_id: number;
    name: string;
    platform: 'openai' | 'anthropic' | 'gateway';
    group_ids: number[];
    remote_group: string;
    concurrency: number;
    in_use?: number;
    model_costs: Record<string, number>;
    sync_status?: string;
    api_key?: string;
    provider_key_id?: string;
}
interface Pool {
    scheduling?: Scheduling;
    upstream_channel_id?: number;
    confirm_upstream_channel_binding?: boolean;
    in_use?: number | null;
    auto_sync?: boolean;
    use_group_rate?: boolean;
    id: number;
    revision: number;
    name: string;
    kind: 'sub2api' | 'new_api';
    base_url: string;
    concurrency: number;
    cost_first: boolean;
    provider_id?: number;
    lines: Line[];
}
const { t } = useI18n();
const emit = defineEmits<{ changed: [] }>()
const panel = ref<HTMLDetailsElement | null>(null)
function startImport(seed: { kind: 'sub2api' | 'new_api'; name: string; url: string; key: string; concurrency: number; groups: number[]; models: string[] }) {
  if (busy.value || (draft.value && !window.confirm(t('upstreamPools.replaceDraft')))) return false
  create()
  const pool = draft.value!
  pool.name = seed.name
  pool.kind = seed.kind
  pool.base_url = seed.url
  pool.concurrency = Math.max(1, seed.concurrency || 1)
  defaultGroupIds.value = [...seed.groups]
  if (seed.key) {
    addLine()
    Object.assign(pool.lines[0], { name: seed.name || 'Key #1', api_key: seed.key, initial_models: [...seed.models] })
  }
  if (panel.value) panel.value.open = true
  void nextTick(() => panel.value?.querySelector('form')?.scrollIntoView?.({block: 'start'}))
  return true
}
defineExpose({ startImport })
const route = useRoute();
const pools = ref<Pool[]>([]), draft = ref<Pool | null>(null), costInputs = ref<string[]>([]), busy = ref(false), error = ref(''), notice = ref('');
const channelOptions = ref<UpstreamChannel[]>([])
const channelBindings = ref<Record<number,ChannelBinding>>({})
async function loadChannels() {
  try {
    const { listUpstreamChannels } = await import('@/api/admin/upstreamChannels')
    const options: UpstreamChannel[] = []
    for (let page = 1; ; page++) {
      const { items, total } = await listUpstreamChannels('',page)
      if (!items?.length) break
      options.push(...items)
      if (!Number.isFinite(total) || options.length >= total) break
    }
    channelOptions.value = options
  } catch {
    channelOptions.value = []
  }
}
const localGroups = ref<{id:number;name:string}[]>([]);
function groupNames(ids: number[] | null | undefined) { return (ids || []).map(id => localGroups.value.find(group => group.id === id)?.name || `#${id}`).join(', ') || '—'; }
async function loadGroups() { try { const result = await (await client()).get('/admin/groups/all'); localGroups.value = Array.isArray(result.data) ? result.data : []; } catch { localGroups.value = []; } }
function cancelDraft() { draft.value = null; inspectedSnapshot.value=''; defaultGroupIds.value=[]; bulkRemote.value=''; bulkGroup.value=0; bulkKeys.value = ''; costInputs.value = []; copyModels.value = []; inspection.value = []; excluded.value = []; providerKeys.value = []; operationKey = ''; operationPayload = ''; }
const ruleFields: { key: 'interval_minutes' | 'rest_minutes' | 'failures' | 'passes' | 'daily_limit' | 'trace_interval_minutes' }[] = [
    { key: 'interval_minutes' },
    { key: 'rest_minutes' },
    { key: 'failures' },
    { key: 'passes' },
    { key: 'daily_limit' },
    { key: 'trace_interval_minutes' }
];
const probeEfforts = ['minimal', 'low', 'medium', 'high', 'xhigh', 'disabled'];
function defaultRule(): Rule { return { enabled: false, group_ids: [], model: 'gpt-6.3-astra', control_effort: 'high', target_effort: 'disabled', mode: 'observe', interval_minutes: 30, rest_minutes: 15, failures: 2, passes: 2, daily_limit: 100, trace_enabled: false, trace_model: 'gpt-6-luna', trace_interval_minutes: 1440 }; }
function setRuleGroups(rule: Rule, event: Event) { rule.group_ids = (event.target as HTMLInputElement).value.split(',').map(s => Number(s.trim())).filter(n => Number.isSafeInteger(n) && n > 0); }
const copyModels = ref<string[]>([]);
function copyQuote(line: Line, index: number) { try {
    const costs = costInputs.value[index]?.trim() ? JSON.parse(costInputs.value[index]) : {};
    if (!costs || typeof costs !== 'object' || Array.isArray(costs))
        throw new Error('Invalid costs');
    costs[copyModels.value[index]] = line.observed_rate;
    costInputs.value[index] = JSON.stringify(costs);
}
catch (e) {
    error.value = String(e);
} }
const providers = ref<{
    id: number;
    name: string;
    site_type: string;
    base_url: string;
}[]>([]), providerKeys = ref<{
    id: string;
    name: string;
    group_name: string;
    available: boolean;
}[]>([]);
const bulkRemote = ref(''), bulkGroup = ref(0);
let operationKey = '', operationPayload = '';
async function loadProviders() { try {
    const all: typeof providers.value = [];
    for (let page = 1;; page++) {
        const result = await (await client()).get('/admin/providers', { params: { search: '', status: '', page, page_size: 100 } });
        const items = result.data.items || [];
        all.push(...items);
        if (!items.length || !Number.isFinite(result.data.total) || all.length >= result.data.total)
            break;
    }
    providers.value = all;
}
catch (e) {
    error.value = String(e);
} }
function selectProvider() {
    const provider = providers.value.find(item => item.id === draft.value?.provider_id);
    if (draft.value && provider) {
        draft.value.kind = provider.site_type === 'newapi' ? 'new_api' : 'sub2api';
        draft.value.base_url = provider.base_url.replace(/\/+$/, '');
        for (const line of draft.value.lines) if (!line.account_id) line.provider_key_id = '';
    }
    void loadKeys();
}
async function loadKeys() { providerKeys.value = []; if (!draft.value?.provider_id)
    return; try {
    const result = await (await client()).get(`/admin/providers/${draft.value.provider_id}/keys`);
    providerKeys.value = result.data.keys || [];
}
catch (e) {
    error.value = String(e);
} }
function applyRule() { const rule = draft.value?.lines[0]?.rule; if (!rule) {
    error.value = t('upstreamPools.configureTheFirstLineRule');
    return;
} for (const line of draft.value?.lines || []) {
    if (line.platform !== 'gateway' && (!bulkRemote.value || line.remote_group === bulkRemote.value) && (!bulkGroup.value || (line.group_ids || []).includes(bulkGroup.value)))
        line.rule = JSON.parse(JSON.stringify(rule)) as Rule;
} }
const bulkKeys = ref('');
const defaultGroupIds = ref<number[]>([])
function fillProviderLine(line: Line) {
  const selected = providerKeys.value.find(key => key.id === line.provider_key_id)
  if (!selected) return
  line.api_key = ''
  line.remote_group = selected.group_name || ''
  line.name = selected.name || line.remote_group || 'Key #' + selected.id
}
function addProviderLines() {
  if (!draft.value) return
  const selected = new Set(draft.value.lines.map(line => line.provider_key_id))
  const available = providerKeys.value.filter(key => key.available && !selected.has(key.id))
  if (available.length + draft.value.lines.length > 100) {
    error.value = t('upstreamPools.tooMany')
    return
  }
  for (const key of available) {
    addLine()
    const line = draft.value.lines[draft.value.lines.length - 1]
    line.provider_key_id = key.id
    fillProviderLine(line)
  }
}
function addBulk() {
  const pool = draft.value
  if (!pool) return
  const seen = new Set(pool.lines.map(l => l.api_key?.trim()))
  const pending = []
  for (const row of bulkKeys.value.split(/\r?\n/)) {
    if (!row.trim()) continue
    const fields = row.trim().split(/[,，\t]/).map(part => part.trim())
    const [group, key, limit] = fields.length === 1 ? ['',fields[0],''] : fields
    const cap = limit ? Number(limit) : pool.concurrency
    if (!key || fields.length>3 || !Number.isSafeInteger(cap) || cap<1 || cap>1000000) {
      error.value = t('upstreamPools.invalidBulk')
      return
    }
    if (seen.has(key)) continue
    seen.add(key)
    pending.push({ group, key, cap })
  }
  if (pending.length + pool.lines.length > 100) {
    error.value = t('upstreamPools.tooMany')
    return
  }
  for (const {group,key,cap} of pending) {
    addLine()
    const line = pool.lines[pool.lines.length - 1]
    line.name = group || pool.name + ' #' + pool.lines.length
    line.remote_group = group
    line.api_key = key
    line.concurrency = cap
  }
  bulkKeys.value = ''
  error.value = ''
}
const previewInputTokens = ref(1000), previewOutputTokens = ref(0)
const previewEndpoint = ref('/v1/responses')
const previewGroup = ref(0), previewModel = ref('gpt-6.3-astra'), previewEffort = ref('disabled'), previewPool = ref(0), previewItems = ref<{
    account_id: number;
    name: string;
    reason: string;
    cost?: number;
    eligible: boolean;
    evidence?: { model:string; effort:string; cost_source:string; samples:number; successes:number; mean_ttft_ms?:number; mean_tps?:number; cost_unit?:'multiplier'|'USD'|'CNY'; estimated_input_tokens?:number; estimated_output_tokens?:number; upstream_protocol?:string };
}[]>([]);
interface InspectionItem { index: number; status: string; detail: string; remote_group?: string; observed_rate?: number; observed_models?: string[] }
const inspection = ref<InspectionItem[]>([]), excluded = ref<number[]>([]), inspectedSnapshot = ref('');
const draftSnapshot = computed(() => JSON.stringify({ draft: draft.value, costs: costInputs.value }));
const inspectionStale = computed(() => inspectedSnapshot.value !== draftSnapshot.value);
const estimatedCalls = computed(() => (draft.value?.lines || []).reduce((sum, line) => {
    const r = line.rule;
    if (!r) return sum;
    const checks = r.enabled && r.interval_minutes > 0 ? Math.ceil(1440 / r.interval_minutes) * 2 : 0;
    const traces = r.trace_enabled && r.trace_interval_minutes > 0 ? Math.ceil(1440 / r.trace_interval_minutes) * 3 : 0;
    return sum + Math.min(r.daily_limit || 0, checks + traces);
}, 0));
async function inspectDraft() {
    if (!draft.value || busy.value) return;
    error.value = ''; if (!validPoolConfiguration(draft.value)) return;
    busy.value = true; inspection.value = []; excluded.value = [];
    try {
        const snapshot = draftSnapshot.value;
        const payload = JSON.parse(JSON.stringify(draft.value)) as Pool;
        payload.lines.forEach((line, index) => { line.model_costs = costInputs.value[index]?.trim() ? JSON.parse(costInputs.value[index]) : {}; });
        const result = await (await client()).post(`${endpoint}/inspect`, payload, { timeout: 120000 });
        inspection.value = result.data.items || []; inspectedSnapshot.value = snapshot;
    } catch (e) { error.value = String(e); } finally { busy.value = false; }
}
function setInitialModels(line: Line, event: Event) {
  const raw = (event.target as HTMLInputElement).value
  line.initial_models = [...new Set(raw.split(/[,，\s]+/).filter(Boolean))]
}
function applyInspectedModels() {
  if (!draft.value || inspectionStale.value) return
  for (const item of inspection.value) {
    const line = draft.value.lines[item.index]
    if (!line || line.account_id || line.platform === 'gateway' || line.initial_models?.length || excluded.value.includes(item.index)) continue
    if (item.observed_models?.length) line.initial_models = [...item.observed_models]
  }
  inspectedSnapshot.value = draftSnapshot.value
}
function removeExcluded() {
    if (!draft.value || inspectionStale.value) return;
    draft.value.lines = draft.value.lines.filter((_, i) => !excluded.value.includes(i));
    costInputs.value = costInputs.value.filter((_, i) => !excluded.value.includes(i));
    copyModels.value = copyModels.value.filter((_, i) => !excluded.value.includes(i));
    excluded.value = []; inspection.value = [];
}
const duplicateDraft = computed(() => {
    const seen = new Set<string>();
    for (const line of draft.value?.lines || []) {
        const key = line.account_id ? `account:${line.account_id}` : line.api_key ? `key:${line.api_key}` : line.provider_key_id ? `provider:${line.provider_key_id}` : '';
        if (key && seen.has(key)) return true;
        if (key) seen.add(key);
    }
    return false;
});
function visibleLines(pool: Pool) {
    const id = Number(route?.query?.account_id);
    const channel = Number(route?.query?.channel_id)
    return pool.lines.filter(line => (!Number.isSafeInteger(id) || id <= 0 || line.account_id === id) &&
      (!Number.isSafeInteger(channel) || channel <= 0 || channelBindings.value[line.account_id]?.channel_id === channel))
}
const filteredPools = computed(() => {
  const poolId = Number(route?.query?.pool_id)
  return pools.value.filter(pool =>
    (!Number.isSafeInteger(poolId) || poolId <= 0 || pool.id === poolId) &&
    (visibleLines(pool).length || (!pool.lines.length && !Number(route?.query?.channel_id) && !Number(route?.query?.account_id)))
  )
})
const endpoint = '/admin/accounts/upstream-pools';
async function load() { busy.value = true; error.value = ''; try {
    const { data } = await (await client()).get<{
        items: Pool[];
        bindings?: Record<number,ChannelBinding>;
    }>(endpoint);
    pools.value = data.items || [];
    channelBindings.value = data.bindings || {};
    previewPool.value = 0;
    previewItems.value = [];
}
catch (e) {
    error.value = String(e);
}
finally {
    busy.value = false;
} }
function create() { cancelDraft(); void loadChannels(); draft.value = { upstream_channel_id: 0, id: 0, revision: 0, name: '', kind: 'sub2api', base_url: '', concurrency: 1, cost_first: false, lines: [] }; costInputs.value = []; }
function edit(pool: Pool) { cancelDraft(); draft.value = JSON.parse(JSON.stringify(pool)) as Pool; for (const line of draft.value.lines) { if (line.rule) { line.rule.control_effort ||= 'high'; line.rule.target_effort ||= 'disabled'; } } draft.value.upstream_channel_id = 0; void loadChannels(); void loadProviders(); void loadKeys(); costInputs.value = pool.lines.map(line => Object.keys(line.model_costs || {}).length ? JSON.stringify(line.model_costs) : ''); }
function toggleScheduling(event: Event) {
    if (!draft.value) return;
    if ((event.target as HTMLInputElement).checked) draft.value.scheduling = { window_minutes: 10, min_samples: 5, min_success_percent: 90, max_ttft_ms: 15000, expected_output_tokens: 1024, quote_ttl_minutes: 30 };
    else delete draft.value.scheduling;
}
function addModelRoute(line: Line) { (line.model_routes ||= []).push({ model: '', protocol: 'inherit', pricing: 'inherit', currency: 'USD' }); }
function resetRoutePrices(route: ModelRoute) { delete route.per_request; delete route.input_per_million; delete route.output_per_million; }
function validPoolConfiguration(pool: Pool): boolean {
    const cfg = pool.scheduling;
    if (cfg && (!Number.isSafeInteger(cfg.window_minutes) || cfg.window_minutes < 1 || cfg.window_minutes > 60 || typeof cfg.min_success_percent !== 'number' || !Number.isFinite(cfg.min_success_percent) || cfg.min_success_percent < 0 || cfg.min_success_percent > 100 || !Number.isSafeInteger(cfg.min_samples) || cfg.min_samples < 1 || cfg.min_samples > 1000000 || !Number.isSafeInteger(cfg.max_ttft_ms) || cfg.max_ttft_ms < 0 || cfg.max_ttft_ms > 3600000 || !Number.isSafeInteger(cfg.expected_output_tokens) || cfg.expected_output_tokens < 1 || cfg.expected_output_tokens > 10000000 || !Number.isSafeInteger(cfg.quote_ttl_minutes) || cfg.quote_ttl_minutes < 1 || cfg.quote_ttl_minutes > 1440)) { error.value = t('upstreamPools.invalidScheduling'); return false; }
    const positive = (value: unknown) => typeof value === 'number' && Number.isFinite(value) && value > 0;
    const nonnegative = (value: unknown) => typeof value === 'number' && Number.isFinite(value) && value >= 0;
    for (const line of pool.lines) {
        const names = new Set<string>();
        for (const route of line.model_routes || []) {
            const name = route.model.trim();
            if (!name || names.has(name) || (route.pricing === 'per_request' && !positive(route.per_request)) || (route.pricing === 'per_token' && (!nonnegative(route.input_per_million) || !nonnegative(route.output_per_million) || (!positive(route.input_per_million) && !positive(route.output_per_million))))) { error.value = t('upstreamPools.invalidModelRoutes'); return false; }
            names.add(name); route.model = name;
        }
    }
    return true;
}
function addLine() { draft.value?.lines.push({ account_id: 0, name: '', platform: 'openai', group_ids: [...defaultGroupIds.value], remote_group: '', concurrency: draft.value?.concurrency || 1, model_costs: {} }); costInputs.value.push(''); }
function setAccountId(line: Line, event: Event) {
    const id = Number((event.target as HTMLInputElement).value);
    line.account_id = Number.isSafeInteger(id) && id > 0 ? id : 0;
    if (line.account_id) { line.api_key = ''; line.provider_key_id = ''; line.initial_models = []; }
}
function setGroups(line: Line, event: Event) { line.group_ids = (event.target as HTMLInputElement).value.split(',').map(s => Number(s.trim())).filter(n => Number.isSafeInteger(n) && n > 0); }
async function save() { if (!draft.value || duplicateDraft.value || busy.value || (draft.value.upstream_channel_id && !draft.value.confirm_upstream_channel_binding))
    return; error.value = ''; notice.value = ''; if (!validPoolConfiguration(draft.value)) return; try {
    draft.value.lines.forEach((line, i) => { const costs: unknown = costInputs.value[i]?.trim() ? JSON.parse(costInputs.value[i]) : {}; if (!costs || typeof costs !== 'object' || Array.isArray(costs) || Object.values(costs).some(v => typeof v !== 'number' || !Number.isFinite(v) || v <= 0))
        throw new Error(t('upstreamPools.modelCostsMustBeA')); line.model_costs = costs as Record<string, number>; });
    busy.value = true;
    const payload = JSON.stringify(draft.value);
    if (operationKey && operationPayload !== payload)
        throw new Error(t('upstreamPools.previousSaveOutcomeIsUncertain'));
    operationKey ||= crypto.randomUUID();
    operationPayload = payload;
    try {
        await (await client()).post(endpoint, draft.value, { headers: { 'Idempotency-Key': operationKey } });
    } catch (e) {
        const rejection = e as { status?: number; response?: {status?: number} }
        const status = rejection.status ?? rejection.response?.status
        if (status && [400, 403, 404, 422].includes(status)) {
            operationKey = ''
            operationPayload = ''
        }
        throw e
    }
    cancelDraft();
    notice.value = t('upstreamPools.saved');
    emit('changed')
    await load();
}
catch (e) {
    error.value = String(e);
}
finally {
    busy.value = false;
} }
async function sync(id: number) { busy.value = true; error.value = ''; try {
    await (await client()).post(`${endpoint}/${id}/sync`, {}, { timeout: 180000 });
    await load();
}
catch (e) {
    error.value = String(e);
}
finally {
    busy.value = false;
} }
async function check(id: number, account_id: number, action: 'probe' | 'trace' | 'release') { if (!window.confirm(action === 'release' ? t('upstreamPools.releaseThisRuleIsolation') : t('upstreamPools.thisCheckIncursUpstreamCosts')))
    return; busy.value = true; error.value = ''; try {
    await (await client()).post(`${endpoint}/${id}/check`, { account_id, action }, { timeout: 180000 });
    emit('changed')
    await load();
}
catch (e) {
    error.value = String(e);
}
finally {
    busy.value = false;
} }
async function preview(id: number) { error.value = ''; if (![previewInputTokens.value, previewOutputTokens.value].every(value => Number.isSafeInteger(value) && value >= 0)) { error.value = t('upstreamPools.invalidPreviewTokens'); return; } busy.value = true; try {
    const { data } = await (await client()).post(`${endpoint}/${id}/preview`, { group_id: previewGroup.value, model: previewModel.value, effort: previewEffort.value, endpoint: previewEndpoint.value, input_tokens: previewInputTokens.value, output_tokens: previewOutputTokens.value });
    previewItems.value = data.items || [];
    previewPool.value = id;
}
catch (e) {
    error.value = String(e);
}
finally {
    busy.value = false;
} }
let loaded = false;
function onToggle(event: Event) {
    if ((event.target as HTMLDetailsElement).open && !loaded) {
        loaded = true;
        void load();
        void loadGroups();
    }
}
</script>
