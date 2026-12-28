import { describe, expect, it, vi } from 'vitest'
import { createLocaleScopeLoader, resolveRouteLocaleScopes } from '../scopes'
import en from '../locales/en'
import zh from '../locales/zh'
import enCore from '../locales/en/core'
import zhCore from '../locales/zh/core'
import enConsole from '../locales/en/console'
import zhConsole from '../locales/zh/console'
import enAdmin from '../locales/en/adminLazy'
import zhAdmin from '../locales/zh/adminLazy'
import enSupplier from '../locales/en/supplier'
import zhSupplier from '../locales/zh/supplier'

function leaves(value: Record<string, unknown>, prefix = ''): [string, unknown][] {
  return Object.entries(value).flatMap(([key, child]) => {
    const path = prefix ? `${prefix}.${key}` : key
    return child && typeof child === 'object' ? leaves(child as Record<string, unknown>, path) : [[path, child]]
  })
}

describe('locale scope loading', () => {
  it('keeps public boot small and covers new customer routes, observers and administrator shells', () => {
    expect(resolveRouteLocaleScopes('/login', false, false)).toEqual(['core'])
    for (const path of ['/connect', '/billing', '/model-plaza', '/payment/result', '/usage']) {
      expect(resolveRouteLocaleScopes(path, false, false)).toEqual(['core', 'console'])
    }
    expect(resolveRouteLocaleScopes('/dashboard', true, true)).toEqual(['core', 'console', 'admin', 'supplier'])
    expect(resolveRouteLocaleScopes("/supplier/accounts", true, false)).toEqual(["core", "console", "admin", "supplier"])
    expect(resolveRouteLocaleScopes('/register', false, false)).toEqual(['core', 'supplier'])
  })

  it('preserves every catalogue leaf and all existing public/shared translations in both languages', () => {
    for (const [full, core, consoleMessages, admin, supplier] of [[en, enCore, enConsole, enAdmin, enSupplier], [zh, zhCore, zhConsole, zhAdmin, zhSupplier]]) {
      const complete = Object.fromEntries(leaves(full))
      expect(Object.fromEntries([...leaves(core), ...leaves(consoleMessages), ...leaves(admin), ...leaves(supplier)])).toEqual(complete)
      for (const [key, value] of leaves(core)) expect(complete[key], key).toEqual(value)
      expect(core).not.toHaveProperty('admin')
      expect(consoleMessages).not.toHaveProperty('admin.accounts')
      for (const key of ['admin.users.roles.user', 'admin.usage.group', 'admin.dashboard.timeRange']) {
        expect(Object.fromEntries(leaves(consoleMessages))[key], key).toEqual(complete[key])
      }
    }
  })

  it('coalesces concurrent requests and retries rejected chunks without marking them loaded', async () => {
    const load = vi.fn().mockRejectedValueOnce(new Error('offline')).mockResolvedValue(undefined)
    const loader = createLocaleScopeLoader(load)
    await expect(Promise.all([loader.ensure('en', ['core']), loader.ensure('en', ['core'])])).rejects.toThrow('offline')
    expect(load).toHaveBeenCalledTimes(1)
    await loader.ensure('en', ['core'])
    await loader.ensure('en', ['core'])
    expect(load).toHaveBeenCalledTimes(2)
  })

  it('finishes scopes added by navigation while a language switch is pending', async () => {
    let release!: () => void
    const load = vi.fn(async (locale, scope) => {
      if (locale === 'zh' && scope === 'core') await new Promise<void>(resolve => { release = resolve })
    })
    const loader = createLocaleScopeLoader(load)
    const switchLanguage = loader.ensureActive('zh')
    await Promise.resolve()
    await loader.ensure('en', ['console', 'admin'])
    release()
    await switchLanguage
    expect(load).toHaveBeenCalledWith('zh', 'console')
    expect(load).toHaveBeenCalledWith('zh', 'admin')
  })
})
