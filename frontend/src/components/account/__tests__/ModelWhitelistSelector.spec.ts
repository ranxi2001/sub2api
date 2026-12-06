import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import {
  BUILTIN_PLATFORM_CATALOG,
  resetPlatformCatalog,
  setPlatformCatalog
} from '@/constants/platformCatalog'

const {
  copyToClipboard,
  showError,
  showSuccess,
  showInfo,
  showWarning,
  syncUpstreamModels,
  syncUpstreamModelsPreview
} = vi.hoisted(() => ({
  copyToClipboard: vi.fn().mockResolvedValue(true),
  showError: vi.fn(),
  showSuccess: vi.fn(),
  showInfo: vi.fn(),
  showWarning: vi.fn(),
  syncUpstreamModels: vi.fn(),
  syncUpstreamModelsPreview: vi.fn()
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, string>) => {
        if (key === 'common.copy') return '复制'
        if (key === 'admin.accounts.modelMappingConflict') return `Model mapping conflict: ${params?.from} → ${params?.to}`
        if (key === 'admin.accounts.syncUpstreamModelsError') return `Sync failed: ${params?.message}`
        return key
      }
    })
  }
})

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError,
    showSuccess,
    showInfo,
    showWarning
  })
}))

vi.mock('@/api/admin/accounts', () => ({
  accountsAPI: {
    syncUpstreamModels,
    syncUpstreamModelsPreview
  }
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({
    copyToClipboard
  })
}))

import ModelWhitelistSelector from '../ModelWhitelistSelector.vue'

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((done, fail) => {
    resolve = done
    reject = fail
  })
  return { promise, resolve, reject }
}

function mountSelector(props: Record<string, unknown> = {}) {
  return mount(ModelWhitelistSelector, {
    props: {
      modelValue: [],
      platform: 'openai',
      ...props,
    },
    global: {
      stubs: {
        ModelIcon: true
      }
    }
  })
}

function syncButton(wrapper: ReturnType<typeof mountSelector>) {
  return wrapper.get('[data-testid="sync-upstream-models"]')
}

function findModelRow(wrapper: ReturnType<typeof mountSelector>, modelId: string) {
  const row = wrapper
    .findAll('[data-testid="model-option"]')
    .find(candidate => candidate.text().includes(modelId))

  if (!row) {
    throw new Error(`Model row not found: ${modelId}`)
  }

  return row
}

describe('ModelWhitelistSelector', () => {
  it.each(['new_api', 'sub2api'] as const)('fetches %s gateway preview into an editable whitelist and preserves live aliases', async (kind) => {
    syncUpstreamModelsPreview.mockResolvedValue({ models: ['live', 'new'], discovery_source: 'upstream' })
    const credentials = { platform: 'gateway', type: 'gateway', upstream_kind: kind,
      account_id: 46, api_key: '', base_url: 'https://draft.example', proxy_id: 7 }
    const wrapper = mountSelector({ platform: 'gateway', modelValue: ['old'],
      modelMappings: [{ from: 'public', to: 'live' }], syncCredentials: credentials })
    await syncButton(wrapper).trigger('click')
    await flushPromises()
    expect(syncUpstreamModelsPreview).toHaveBeenCalledWith(credentials)
    expect(syncUpstreamModels).not.toHaveBeenCalled()
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([['live', 'new']])
    expect(wrapper.emitted('update:modelMappings')?.at(-1)).toEqual([[{ from: 'public', to: 'live' }]])
  })

  beforeEach(() => {
    copyToClipboard.mockClear()
    showError.mockReset()
    showSuccess.mockReset()
    showInfo.mockReset()
    showWarning.mockReset()
    syncUpstreamModels.mockReset()
    syncUpstreamModelsPreview.mockReset()
  })

  afterEach(() => {
    resetPlatformCatalog()
  })

  it.each(['gateway', 'anthropic', 'openai', 'gemini', 'antigravity', 'grok', 'kimi', 'zhipu', 'deepseek', 'minimax', 'opencode_go', 'command_code', 'cline', 'mistral'])(
    'supports upstream sync for %s saved accounts and creation previews',
    (platform) => {
      const wrappers = [
        mountSelector({ platform, accountId: 46 }),
        mountSelector({ platform, syncCredentials: { platform, type: 'apikey', api_key: 'test-key' } })
      ]
      for (const wrapper of wrappers) {
        expect(wrapper.findAll('button').some(button => button.text() === 'admin.accounts.syncUpstreamModels')).toBe(true)
        wrapper.unmount()
      }
    }
  )

  it.each(['typesafe', 'unregistered'])(
    'hides upstream sync for unsupported %s saved accounts and creation previews',
    (platform) => {
      const wrappers = [
        mountSelector({ platform, accountId: 46 }),
        mountSelector({ platform, syncCredentials: { platform, type: 'apikey', api_key: 'test-key' } })
      ]
      for (const wrapper of wrappers) {
        expect(wrapper.findAll('button').some(button => button.text() === 'admin.accounts.syncUpstreamModels')).toBe(false)
        wrapper.unmount()
      }
      expect(syncUpstreamModels).not.toHaveBeenCalled()
      expect(syncUpstreamModelsPreview).not.toHaveBeenCalled()
    }
  )

  it('requires a supported request builder for newly registered platforms', async () => {
    const wrapper = mountSelector({ platform: 'acme_router', accountId: 46 })
    const platforms = [
      ...BUILTIN_PLATFORM_CATALOG.platforms,
      { id: 'acme_router', display_name: 'Acme Router', gateway: 'openai' as const, cn_provider: false }
    ]
    setPlatformCatalog({ ...BUILTIN_PLATFORM_CATALOG, platforms })
    await flushPromises()
    expect(wrapper.findAll('button').some(button => button.text() === 'admin.accounts.syncUpstreamModels')).toBe(false)

    setPlatformCatalog({
      ...BUILTIN_PLATFORM_CATALOG,
      platforms: platforms.map(spec => spec.id === 'acme_router'
        ? { ...spec, multi_protocol: { default_mode: 'default', routing: 'by_inbound', modes: [] } }
        : spec)
    })
    await flushPromises()
    expect(wrapper.findAll('button').some(button => button.text() === 'admin.accounts.syncUpstreamModels')).toBe(true)
    wrapper.unmount()
  })

  it.each(['claude-*', '*', 'gpt-*-mini'])(
    'rejects wildcard whitelist entry %s without clearing the input', async (model) => {
      const wrapper = mountSelector({ modelValue: ['gpt-5'] })
      const input = wrapper.get('input[placeholder="admin.accounts.enterCustomModelName"]')
      await input.setValue(model)
      await wrapper.findAll('button').find(button => button.text() === 'admin.accounts.addModel')!.trigger('click')

      expect(wrapper.emitted('update:modelValue')).toBeUndefined()
      expect(showInfo).toHaveBeenCalledWith('admin.accounts.modelWildcardNotSupported')
      expect((input.element as HTMLInputElement).value).toBe(model)
    }
  )

  it('rejects wildcard entries submitted with Enter and accepts a corrected exact model', async () => {
    const wrapper = mountSelector()
    const input = wrapper.get('input[placeholder="admin.accounts.enterCustomModelName"]')
    await input.setValue(' claude-* ')
    await input.trigger('keydown.enter')
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(showInfo).toHaveBeenCalledWith('admin.accounts.modelWildcardNotSupported')

    await input.setValue(' claude-sonnet-4-5 ')
    await input.trigger('keydown.enter')
    expect(wrapper.emitted('update:modelValue')).toEqual([[['claude-sonnet-4-5']]])
    expect((input.element as HTMLInputElement).value).toBe('')
  })

  it('rejects a custom whitelist model that is already mapped to a different target', async () => {
    const wrapper = mountSelector({ modelMappings: [{ from: 'gpt-latest', to: 'deepseek-chat' }] })
    await wrapper.get('input[placeholder="admin.accounts.enterCustomModelName"]').setValue(' gpt-latest ')
    await wrapper.findAll('button').find(button => button.text() === 'admin.accounts.addModel')!.trigger('click')

    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(showInfo).toHaveBeenCalledWith(expect.stringContaining('gpt-latest → deepseek-chat'))
  })

  it('keeps the existing duplicate identity warning before checking mappings', async () => {
    const wrapper = mountSelector({ modelValue: ['gpt-latest'], modelMappings: [{ from: 'gpt-latest', to: 'deepseek-chat' }] })
    await wrapper.get('input[placeholder="admin.accounts.enterCustomModelName"]').setValue('gpt-latest')
    await wrapper.findAll('button').find(button => button.text() === 'admin.accounts.addModel')!.trigger('click')
    expect(showInfo).toHaveBeenCalledWith('admin.accounts.modelExists')
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('allows matching identity mapping as a whitelist model', async () => {
    const wrapper = mountSelector({ modelMappings: [{ from: 'gpt-latest', to: 'gpt-latest' }] })
    await wrapper.get('input[placeholder="admin.accounts.enterCustomModelName"]').setValue('gpt-latest')
    await wrapper.findAll('button').find(button => button.text() === 'admin.accounts.addModel')!.trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([[['gpt-latest']]])
  })

  it('still allows custom models without a mapping prop', async () => {
    const wrapper = mountSelector()
    await wrapper.get('input[placeholder="admin.accounts.enterCustomModelName"]').setValue('custom-model')
    await wrapper.findAll('button').find(button => button.text() === 'admin.accounts.addModel')!.trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([[['custom-model']]])
  })

  it('copies a model ID without selecting the model', async () => {
    const wrapper = mountSelector()
    await wrapper.get('div.cursor-pointer').trigger('click')

    const row = findModelRow(wrapper, 'gpt-5.6-sol')

    const copyButton = row.get('[data-testid="copy-model-id"]')
    expect(copyButton.attributes('aria-label')).toBe('复制 gpt-5.6-sol')

    await copyButton.trigger('click')
    await flushPromises()

    expect(copyToClipboard).toHaveBeenCalledWith('gpt-5.6-sol')
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('keeps the existing model selection behavior', async () => {
    const wrapper = mountSelector()
    await wrapper.get('div.cursor-pointer').trigger('click')

    const row = findModelRow(wrapper, 'gpt-5.6-sol')
    await row.get('[data-testid="select-model"]').trigger('click')

    expect(wrapper.emitted('update:modelValue')).toEqual([[['gpt-5.6-sol']]])
    expect(copyToClipboard).not.toHaveBeenCalled()
  })

  it('replaces saved models and removes only mappings whose targets are no longer live', async () => {
    syncUpstreamModels.mockResolvedValue({
      models: [' gpt-image-2 ', 'gpt-image-2', 'new-image', '', '*'],
      discovery_source: 'upstream'
    })
    const mappings = [
      { from: 'paint', to: 'gpt-image-2' },
      { from: 'old-paint', to: 'removed-image' },
      { from: 'legacy-*', to: 'gpt-image-2' }
    ]
    const wrapper = mountSelector({
      accountId: 46,
      modelValue: ['gpt-image-2', 'removed-image'],
      modelMappings: mappings
    })

    await syncButton(wrapper).trigger('click')
    await flushPromises()

    expect(syncUpstreamModels).toHaveBeenCalledWith(46)
    expect(wrapper.emitted('update:modelValue')).toEqual([[['gpt-image-2', 'new-image']]])
    expect(wrapper.emitted('update:modelMappings')).toEqual([[[
      { from: 'paint', to: 'gpt-image-2' },
      { from: 'legacy-*', to: 'gpt-image-2' }
    ]]])
    expect(wrapper.props('modelMappings')).toEqual(mappings)
    expect(showSuccess).toHaveBeenCalledWith('admin.accounts.syncUpstreamModelsSuccess')
    expect(wrapper.emitted('upstream-synced')).toBeUndefined()
  })

  it('also replaces the creation preview without clearing models first', async () => {
    syncUpstreamModelsPreview.mockResolvedValue({
      models: ['target'], discovery_source: 'upstream'
    })
    const wrapper = mountSelector({
      modelValue: ['removed-model'],
      modelMappings: [{ from: 'public-alias', to: 'target' }, { from: 'retired-alias', to: 'retired-target' }],
      syncCredentials: { platform: 'openai', type: 'apikey', api_key: 'test-key' }
    })

    await syncButton(wrapper).trigger('click')
    await flushPromises()

    expect(wrapper.emitted('update:modelValue')).toEqual([[['target']]])
    expect(wrapper.emitted('update:modelMappings')).toEqual([[[{ from: 'public-alias', to: 'target' }]]])
    expect(wrapper.emitted('upstream-synced')).toEqual([[]])
  })

  it('keeps a live alias target when its public name is also advertised upstream', async () => {
    syncUpstreamModels.mockResolvedValue({
      models: ['public-model', 'target'], discovery_source: 'upstream'
    })
    const wrapper = mountSelector({
      accountId: 46,
      modelValue: ['removed-model'],
      modelMappings: [{ from: 'public-model', to: 'target' }]
    })

    await syncButton(wrapper).trigger('click')
    await flushPromises()

    expect(wrapper.emitted('update:modelValue')).toEqual([[['target']]])
    expect(wrapper.emitted('update:modelMappings')).toEqual([[[{ from: 'public-model', to: 'target' }]]])
  })

  it('reports a removal-only sync as a change', async () => {
    syncUpstreamModels.mockResolvedValue({ models: ['live-model'], discovery_source: 'upstream' })
    const wrapper = mountSelector({ accountId: 46, modelValue: ['live-model', 'removed-model'] })

    await syncButton(wrapper).trigger('click')
    await flushPromises()

    expect(wrapper.emitted('update:modelValue')).toEqual([[['live-model']]])
    expect(showSuccess).toHaveBeenCalledWith('admin.accounts.syncUpstreamModelsSuccess')
    expect(showInfo).not.toHaveBeenCalledWith('admin.accounts.syncUpstreamModelsNoChanges')
  })

  it('reports removing only a stale alias as a change', async () => {
    syncUpstreamModels.mockResolvedValue({ models: ['live-model'], discovery_source: 'upstream' })
    const wrapper = mountSelector({
      accountId: 46, modelValue: ['live-model'],
      modelMappings: [{ from: 'retired-alias', to: 'retired-target' }]
    })

    await syncButton(wrapper).trigger('click')
    await flushPromises()

    expect(wrapper.emitted('update:modelMappings')).toEqual([[[]]])
    expect(showSuccess).toHaveBeenCalledWith('admin.accounts.syncUpstreamModelsSuccess')
    expect(showInfo).not.toHaveBeenCalledWith('admin.accounts.syncUpstreamModelsNoChanges')
  })

  it('reports no change when the same whitelist arrives in a different order', async () => {
    syncUpstreamModels.mockResolvedValue({ models: ['second', 'first'], discovery_source: 'upstream' })
    const wrapper = mountSelector({
      accountId: 46, modelValue: ['first', 'second'],
      modelMappings: [{ from: 'alias', to: 'first' }]
    })

    await syncButton(wrapper).trigger('click')
    await flushPromises()

    expect(showInfo).toHaveBeenCalledWith('admin.accounts.syncUpstreamModelsNoChanges')
    expect(showSuccess).not.toHaveBeenCalled()
  })

  it.each([{ models: [] }, { models: ['', '  '] }, { models: ['*', 'gpt-*'] }])(
    'keeps the draft when upstream has no concrete model IDs: %j',
    async ({ models }) => {
      syncUpstreamModels.mockResolvedValue({ models, discovery_source: 'upstream' })
      const wrapper = mountSelector({
        accountId: 46, modelValue: ['existing-model'],
        modelMappings: [{ from: 'alias', to: 'existing-model' }]
      })

      await syncButton(wrapper).trigger('click')
      await flushPromises()

      expect(wrapper.emitted('update:modelValue')).toBeUndefined()
      expect(wrapper.emitted('update:modelMappings')).toBeUndefined()
      expect(showInfo).toHaveBeenCalledWith('admin.accounts.syncUpstreamModelsEmpty')
      expect(showSuccess).not.toHaveBeenCalled()
    }
  )

  it('warns when model IDs sync but capability metadata is incomplete', async () => {
    syncUpstreamModels.mockResolvedValue({
      models: ['x-preview-f-free'],
      discovery_source: 'upstream',
      warnings: [
        {
          code: 'upstream_model_metadata_incomplete',
          message: 'Model IDs were synced, but capability metadata could not be updated.'
        }
      ]
    })
    const wrapper = mount(ModelWhitelistSelector, {
      props: {
        modelValue: [],
        platform: 'openai',
        accountId: 46
      },
      global: {
        stubs: {
          ModelIcon: true
        }
      }
    })

    const syncButton = wrapper
      .findAll('button')
      .find(button => button.text() === 'admin.accounts.syncUpstreamModels')
    expect(syncButton).toBeDefined()
    await syncButton!.trigger('click')
    await flushPromises()

    expect(wrapper.emitted('update:modelValue')).toEqual([[['x-preview-f-free']]])
    expect(showWarning).toHaveBeenCalledWith('admin.accounts.syncUpstreamModelsMetadataIncomplete')
    expect(showSuccess).not.toHaveBeenCalled()
  })

  it('shows the backend message when upstream sync is rejected', async () => {
    syncUpstreamModels.mockRejectedValue({
      status: 400,
      code: 'BAD_REQUEST',
      message: 'Vertex API key accounts do not support upstream model listing'
    })
    const wrapper = mountSelector({ platform: 'gemini', accountId: 174 })

    const syncButton = wrapper
      .findAll('button')
      .find(button => button.text() === 'admin.accounts.syncUpstreamModels')
    expect(syncButton).toBeDefined()
    await syncButton!.trigger('click')
    await flushPromises()

    expect(showError).toHaveBeenCalledWith(
      'Sync failed: Vertex API key accounts do not support upstream model listing'
    )
  })

  it('shows success and a partial warning when some capabilities were saved', async () => {
    syncUpstreamModels.mockResolvedValue({
      models: ['gpt-6-astra', 'gpt-image-2'],
      discovery_source: 'upstream',
      warnings: [
        {
          code: 'upstream_model_metadata_partial',
          message: 'Some model capabilities were saved; remaining models are still incomplete.'
        }
      ]
    })
    const wrapper = mount(ModelWhitelistSelector, {
      props: {
        modelValue: [],
        platform: 'openai',
        accountId: 46
      },
      global: {
        stubs: {
          ModelIcon: true
        }
      }
    })

    const syncButton = wrapper
      .findAll('button')
      .find(button => button.text() === 'admin.accounts.syncUpstreamModels')
    expect(syncButton).toBeDefined()
    await syncButton!.trigger('click')
    await flushPromises()

    expect(wrapper.emitted('update:modelValue')).toEqual([[['gpt-6-astra', 'gpt-image-2']]])
    expect(showSuccess).toHaveBeenCalledWith('admin.accounts.syncUpstreamModelsSuccess')
    expect(showWarning).toHaveBeenCalledWith('admin.accounts.syncUpstreamModelsMetadataPartial')
  })

  it('reports a successful preview so account creation can persist metadata', async () => {
    syncUpstreamModelsPreview.mockResolvedValue({
      models: ['x-preview-f-free'],
      discovery_source: 'upstream',
      metadata: {
        'x-preview-f-free': {
          id: 'x-preview-f-free',
          reasoning: true,
          supported_reasoning_levels: ['low', 'high', 'max'],
        },
      },
    })
    const wrapper = mountSelector({
      syncCredentials: {
        platform: 'openai',
        type: 'apikey',
        base_url: 'https://opencode.ai/zen/v1',
        api_key: 'test-key',
      },
    })
    const syncButton = wrapper
      .findAll('button')
      .find(button => button.text() === 'admin.accounts.syncUpstreamModels')

    expect(syncButton).toBeDefined()
    await syncButton?.trigger('click')
    await flushPromises()

    expect(syncUpstreamModelsPreview).toHaveBeenCalledOnce()
    expect(wrapper.emitted('upstream-synced')).toEqual([[]])
    expect(wrapper.emitted('update:modelValue')).toEqual([[['x-preview-f-free']]])
  })

  it('shows structured API errors and retries with the latest unsaved credentials', async () => {
    syncUpstreamModelsPreview.mockRejectedValueOnce({
      status: 502,
      message: 'Upstream model list request failed with HTTP 401',
    }).mockResolvedValueOnce({ models: ['draft-model'], discovery_source: 'upstream' })
    const wrapper = mountSelector({
      syncCredentials: { platform: 'openai', type: 'apikey', base_url: 'https://first.example/v1', api_key: 'first-test-key' },
    })
    const syncButton = wrapper.findAll('button').find(button => button.text() === 'admin.accounts.syncUpstreamModels')!
    await syncButton.trigger('click')
    await flushPromises()

    expect(showError).toHaveBeenCalledWith('Sync failed: Upstream model list request failed with HTTP 401')
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(wrapper.emitted('upstream-synced')).toBeUndefined()
    expect(syncButton.attributes('disabled')).toBeUndefined()

    const editedCredentials = { platform: 'openai', type: 'apikey', base_url: 'https://second.example/v1', api_key: 'second-test-key', proxy_id: 7 }
    await wrapper.setProps({ syncCredentials: editedCredentials })
    await syncButton.trigger('click')
    await flushPromises()

    expect(syncUpstreamModelsPreview).toHaveBeenLastCalledWith(editedCredentials)
    expect(syncUpstreamModels).not.toHaveBeenCalled()
    expect(wrapper.emitted('update:modelValue')).toEqual([[['draft-model']]])
    expect(wrapper.emitted('upstream-synced')).toEqual([[]])
  })

  it('does not append configured fallback IDs', async () => {
    syncUpstreamModels.mockResolvedValue({
      models: ['composer-2.5'],
      discovery_source: 'configured_fallback',
      warnings: [{ code: 'grok_model_catalog_configured_fallback', message: 'fallback' }]
    })
    const wrapper = mountSelector({ platform: 'grok', accountId: 46, modelValue: ['grok-4.7'] })
    const button = wrapper.findAll('button').find(b => b.text() === 'admin.accounts.syncUpstreamModels')!
    await button.trigger('click')
    await flushPromises()
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(wrapper.emitted('update:modelMappings')).toBeUndefined()
    expect(showWarning).toHaveBeenCalledWith('admin.accounts.grokModelDiagnostics.configuredFallback')
    expect(showSuccess).not.toHaveBeenCalled()
    expect(wrapper.emitted('upstream-sync-finished')).toHaveLength(1)
  })

  it('replaces stale model IDs even when capability metadata is incomplete', async () => {
    syncUpstreamModels.mockResolvedValue({
      models: ['grok-4.7'],
      discovery_source: 'upstream',
      warnings: [{ code: 'upstream_model_metadata_incomplete', message: 'incomplete' }]
    })
    const wrapper = mountSelector({ platform: 'grok', accountId: 46, modelValue: ['grok-4'] })
    const button = wrapper.findAll('button').find(b => b.text() === 'admin.accounts.syncUpstreamModels')!
    await button.trigger('click')
    await flushPromises()
    expect(wrapper.emitted('update:modelValue')).toEqual([[['grok-4.7']]])
    expect(showWarning).toHaveBeenCalledWith('admin.accounts.syncUpstreamModelsMetadataIncomplete')
    expect(showSuccess).not.toHaveBeenCalled()
    expect(wrapper.emitted('upstream-sync-finished')).toHaveLength(1)
    expect(wrapper.emitted('upstream-synced')).toBeUndefined()
  })

  it('keeps the draft when a sync omits its discovery source', async () => {
    syncUpstreamModels.mockResolvedValue({ models: ['gpt-6'] })
    const wrapper = mountSelector({
      platform: 'openai', accountId: 46, modelValue: ['gpt-5.6-sol'],
      modelMappings: [{ from: 'latest', to: 'gpt-5.6-sol' }]
    })
    await syncButton(wrapper).trigger('click')
    await flushPromises()
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(wrapper.emitted('update:modelMappings')).toBeUndefined()
    expect(showSuccess).not.toHaveBeenCalled()
    expect(wrapper.emitted('upstream-sync-finished')).toHaveLength(1)
    expect(wrapper.emitted('upstream-synced')).toBeUndefined()
  })

  it('keeps creation preview on the original upstream-synced event only', async () => {
    syncUpstreamModelsPreview.mockResolvedValue({
      models: ['grok-4.7'],
      discovery_source: 'upstream'
    })
    const wrapper = mountSelector({
      syncCredentials: {
        platform: 'grok',
        type: 'apikey',
        base_url: 'https://api.x.ai/v1',
        api_key: 'xai-test'
      }
    })
    const button = wrapper.findAll('button').find(b => b.text() === 'admin.accounts.syncUpstreamModels')!
    await button.trigger('click')
    await flushPromises()
    expect(syncUpstreamModels).not.toHaveBeenCalled()
    expect(wrapper.emitted('upstream-synced')).toEqual([[]])
    expect(wrapper.emitted('upstream-sync-finished')).toBeUndefined()
    expect(wrapper.emitted('update:modelValue')).toEqual([[['grok-4.7']]])
  })

  it('does not mark a creation preview synced when the catalog is only a configured fallback', async () => {
    syncUpstreamModelsPreview.mockResolvedValue({
      models: ['composer-2.5'],
      discovery_source: 'configured_fallback',
      warnings: [{ code: 'grok_model_catalog_configured_fallback', message: 'fallback' }]
    })
    const wrapper = mountSelector({
      syncCredentials: {
        platform: 'grok',
        type: 'apikey',
        api_key: 'xai-test'
      }
    })
    const button = wrapper.findAll('button').find(b => b.text() === 'admin.accounts.syncUpstreamModels')!
    await button.trigger('click')
    await flushPromises()
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(wrapper.emitted('upstream-synced')).toBeUndefined()
    expect(wrapper.emitted('upstream-sync-finished')).toBeUndefined()
    expect(showWarning).toHaveBeenCalledWith('admin.accounts.grokModelDiagnostics.configuredFallback')
    expect(showSuccess).not.toHaveBeenCalled()
  })

  it('emits completion when a saved account sync fails so the last attempt can refresh', async () => {
    syncUpstreamModels.mockRejectedValue({
      status: 502,
      message: 'upstream unavailable'
    })
    const wrapper = mountSelector({ platform: 'grok', accountId: 46, modelValue: ['grok-4.7'] })
    const button = wrapper.findAll('button').find(b => b.text() === 'admin.accounts.syncUpstreamModels')!
    await button.trigger('click')
    await flushPromises()
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(wrapper.emitted('update:modelMappings')).toBeUndefined()
    expect(showError).toHaveBeenCalled()
    expect(showSuccess).not.toHaveBeenCalled()
    expect(wrapper.emitted('upstream-sync-finished')).toHaveLength(1)
  })

  it('shows the upstream sync button for OpenCode Go create-account credentials', () => {
    const wrapper = mountSelector({
      platform: 'opencode_go',
      syncCredentials: {
        platform: 'opencode_go',
        type: 'apikey',
        base_url: 'https://opencode.ai/zen/go/v1',
        api_key: 'sk-test',
      },
    })
    const syncButton = wrapper
      .findAll('button')
      .find(button => button.text() === 'admin.accounts.syncUpstreamModels')

    expect(syncButton).toBeDefined()
    expect(syncButton?.exists()).toBe(true)
  })

  it('can hide only the built-in trigger while retaining its public sync action', async () => {
    syncUpstreamModels.mockResolvedValue({ models: ['grok-4.7'], discovery_source: 'upstream' })
    const wrapper = mountSelector({ platform: 'grok', accountId: 46, showSyncButton: false })
    expect(wrapper.find('[data-testid="sync-upstream-models"]').exists()).toBe(false)
    await wrapper.vm.syncUpstreamModels()
    await flushPromises()
    expect(syncUpstreamModels).toHaveBeenCalledTimes(1)
    expect(syncUpstreamModels).toHaveBeenCalledWith(46)
    expect(wrapper.emitted('update:modelValue')).toEqual([[['grok-4.7']]])
    expect(wrapper.emitted('upstream-sync-finished')).toEqual([[]])
    wrapper.unmount()
  })

  it('does not overwrite a whitelist edited while discovery is pending', async () => {
    const pending = deferred<any>()
    syncUpstreamModels.mockReturnValue(pending.promise)
    const wrapper = mountSelector({ platform: 'openai', accountId: 1, modelValue: ['old'] })
    const sync = wrapper.vm.syncUpstreamModels()
    await wrapper.setProps({ modelValue: ['manual-choice'], modelMappings: [{ from: 'alias', to: 'manual-choice' }] })
    pending.resolve({ models: ['upstream-new'], discovery_source: 'upstream' })
    await sync
    await flushPromises()
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(wrapper.emitted('update:modelMappings')).toBeUndefined()
    expect(wrapper.vm.isSyncingUpstream).toBe(false)
    wrapper.unmount()
  })

  it('keeps the public busy flag on the newer sync when an older account sync settles', async () => {
    const first = deferred<any>()
    const second = deferred<any>()
    syncUpstreamModels.mockImplementation((id: number) => (id === 1 ? first.promise : second.promise))
    const wrapper = mountSelector({ platform: 'grok', accountId: 1, modelValue: ['a-local'], showSyncButton: false })

    const firstSync = wrapper.vm.syncUpstreamModels()
    expect(wrapper.vm.isSyncingUpstream).toBe(true)

    await wrapper.setProps({ accountId: 2, modelValue: ['b-local'] })
    expect(wrapper.vm.isSyncingUpstream).toBe(false)
    const secondSync = wrapper.vm.syncUpstreamModels()
    expect(wrapper.vm.isSyncingUpstream).toBe(true)

    first.resolve({ models: ['a-private-catalog'], discovery_source: 'upstream' })
    await firstSync
    await flushPromises()
    expect(wrapper.vm.isSyncingUpstream).toBe(true)
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(wrapper.emitted('upstream-sync-finished')).toBeUndefined()
    expect(showSuccess).not.toHaveBeenCalled()
    expect(showWarning).not.toHaveBeenCalled()
    expect(showError).not.toHaveBeenCalled()

    second.resolve({ models: ['b-catalog'], discovery_source: 'upstream' })
    await secondSync
    await flushPromises()
    expect(wrapper.vm.isSyncingUpstream).toBe(false)
    expect(wrapper.emitted('update:modelValue')).toEqual([[['b-catalog']]])
    expect(wrapper.emitted('upstream-sync-finished')).toEqual([[]])
    expect(showSuccess).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it.each([
    { field: 'base URL', changes: { base_url: 'https://second.example/v1' } },
    { field: 'API key', changes: { api_key: 'second-test-key' } }
  ])('ignores an old creation preview after its $field changes while a new preview is pending', async ({ changes }) => {
    const first = deferred<any>()
    const second = deferred<any>()
    syncUpstreamModelsPreview.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)
    const initialCredentials = {
      platform: 'openai', type: 'apikey', base_url: 'https://first.example/v1', api_key: 'first-test-key'
    }
    const wrapper = mountSelector({
      syncCredentials: initialCredentials,
      modelValue: ['a-local'],
      modelMappings: [{ from: 'a-alias', to: 'a-target' }]
    })
    const firstSync = wrapper.vm.syncUpstreamModels()
    expect(wrapper.vm.isSyncingUpstream).toBe(true)

    const nextCredentials = { ...initialCredentials, ...changes }
    await wrapper.setProps({
      syncCredentials: nextCredentials,
      modelValue: ['b-local'],
      modelMappings: [{ from: 'b-alias', to: 'b-target' }]
    })
    expect(wrapper.vm.isSyncingUpstream).toBe(false)
    const secondSync = wrapper.vm.syncUpstreamModels()
    await flushPromises()
    expect(syncUpstreamModelsPreview).toHaveBeenNthCalledWith(1, initialCredentials)
    expect(syncUpstreamModelsPreview).toHaveBeenNthCalledWith(2, nextCredentials)
    expect(wrapper.vm.isSyncingUpstream).toBe(true)
    expect((syncButton(wrapper).element as HTMLButtonElement).disabled).toBe(true)

    first.resolve({
      models: ['a-private-catalog'], discovery_source: 'upstream',
      warnings: [{ code: 'upstream_model_metadata_incomplete', message: 'old preview metadata' }]
    })
    await firstSync
    await flushPromises()
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(wrapper.emitted('update:modelMappings')).toBeUndefined()
    expect(wrapper.emitted('upstream-synced')).toBeUndefined()
    expect(wrapper.emitted('upstream-sync-finished')).toBeUndefined()
    expect(showSuccess).not.toHaveBeenCalled()
    expect(showWarning).not.toHaveBeenCalled()
    expect(showError).not.toHaveBeenCalled()
    expect(showInfo).not.toHaveBeenCalled()
    expect(wrapper.vm.isSyncingUpstream).toBe(true)
    expect((syncButton(wrapper).element as HTMLButtonElement).disabled).toBe(true)

    second.resolve({ models: ['b-target'], discovery_source: 'upstream' })
    await secondSync
    await flushPromises()
    expect(wrapper.emitted('update:modelValue')).toEqual([[['b-target']]])
    expect(wrapper.emitted('update:modelMappings')).toEqual([[[{ from: 'b-alias', to: 'b-target' }]]])
    expect(wrapper.emitted('upstream-synced')).toEqual([[]])
    expect(wrapper.emitted('upstream-sync-finished')).toBeUndefined()
    expect(showSuccess).toHaveBeenCalledTimes(1)
    expect(wrapper.vm.isSyncingUpstream).toBe(false)
    expect((syncButton(wrapper).element as HTMLButtonElement).disabled).toBe(false)
    wrapper.unmount()
  })

  it('still withholds configured fallback ids when the built-in trigger is hidden', async () => {
    syncUpstreamModels.mockResolvedValue({
      models: ['composer-2.5'],
      discovery_source: 'configured_fallback',
      warnings: [{ code: 'grok_model_catalog_configured_fallback', message: 'fallback' }]
    })
    const wrapper = mountSelector({ platform: 'grok', accountId: 46, modelValue: ['grok-4.7'], showSyncButton: false })
    await wrapper.vm.syncUpstreamModels()
    await flushPromises()
    expect(wrapper.find('[data-testid="sync-upstream-models"]').exists()).toBe(false)
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(wrapper.emitted('update:modelMappings')).toBeUndefined()
    expect(showWarning).toHaveBeenCalledWith('admin.accounts.grokModelDiagnostics.configuredFallback')
    expect(showSuccess).not.toHaveBeenCalled()
    expect(wrapper.emitted('upstream-sync-finished')).toEqual([[]])
    wrapper.unmount()
  })

  it('does not apply an older account sync to the current draft or clear its loading', async () => {
    const first = deferred<any>()
    const second = deferred<any>()
    syncUpstreamModels.mockImplementation((id: number) => (id === 1 ? first.promise : second.promise))
    const wrapper = mountSelector({ platform: 'grok', accountId: 1, modelValue: ['a-local'] })
    await syncButton(wrapper).trigger('click')
    expect((syncButton(wrapper).element as HTMLButtonElement).disabled).toBe(true)

    await wrapper.setProps({ accountId: 2, modelValue: ['b-local'] })
    expect((syncButton(wrapper).element as HTMLButtonElement).disabled).toBe(false)
    await syncButton(wrapper).trigger('click')
    expect(syncUpstreamModels).toHaveBeenNthCalledWith(1, 1)
    expect(syncUpstreamModels).toHaveBeenNthCalledWith(2, 2)
    expect((syncButton(wrapper).element as HTMLButtonElement).disabled).toBe(true)

    first.resolve({ models: ['a-private-catalog'], discovery_source: 'upstream' })
    await flushPromises()
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(showSuccess).not.toHaveBeenCalled()
    expect(showWarning).not.toHaveBeenCalled()
    expect(showError).not.toHaveBeenCalled()
    expect(wrapper.emitted('upstream-sync-finished')).toBeUndefined()
    expect((syncButton(wrapper).element as HTMLButtonElement).disabled).toBe(true)

    second.resolve({ models: ['b-catalog'], discovery_source: 'upstream' })
    await flushPromises()
    expect(wrapper.emitted('update:modelValue')).toEqual([[['b-catalog']]])
    expect(showSuccess).toHaveBeenCalledTimes(1)
    expect(wrapper.emitted('upstream-sync-finished')).toHaveLength(1)
    expect((syncButton(wrapper).element as HTMLButtonElement).disabled).toBe(false)
  })

  it('does not toast or finish an older account sync that fails during a newer sync', async () => {
    const first = deferred<any>()
    const second = deferred<any>()
    syncUpstreamModels.mockImplementation((id: number) => (id === 1 ? first.promise : second.promise))
    const wrapper = mountSelector({ platform: 'grok', accountId: 1, modelValue: ['a-local'] })
    await syncButton(wrapper).trigger('click')
    await wrapper.setProps({ accountId: 2, modelValue: ['b-local'] })
    await syncButton(wrapper).trigger('click')

    first.reject({ message: 'old account failure' })
    await flushPromises()
    expect(showError).not.toHaveBeenCalled()
    expect(showSuccess).not.toHaveBeenCalled()
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(wrapper.emitted('upstream-sync-finished')).toBeUndefined()
    expect((syncButton(wrapper).element as HTMLButtonElement).disabled).toBe(true)

    second.reject({ message: 'current failure' })
    await flushPromises()
    expect(showError).toHaveBeenCalledTimes(1)
    expect(wrapper.emitted('upstream-sync-finished')).toHaveLength(1)
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect((syncButton(wrapper).element as HTMLButtonElement).disabled).toBe(false)
  })

  it('does not toast when a saved sync fails after the selector is destroyed', async () => {
    const pending = deferred<any>()
    syncUpstreamModels.mockReturnValue(pending.promise)
    const wrapper = mountSelector({ platform: 'grok', accountId: 46, modelValue: ['grok-4.7'] })
    await syncButton(wrapper).trigger('click')
    wrapper.unmount()
    pending.reject({ message: 'old account failure' })
    await flushPromises()
    expect(showError).not.toHaveBeenCalled()
    expect(showSuccess).not.toHaveBeenCalled()
    expect(showWarning).not.toHaveBeenCalled()
  })
})
