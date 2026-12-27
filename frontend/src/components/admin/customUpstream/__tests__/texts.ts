import { createI18n } from 'vue-i18n'
import common from '@/i18n/locales/en/common'
import customUpstream from '@/i18n/locales/en/customUpstream'
import dashboard from '@/i18n/locales/en/dashboard'
import priceCatalog from '@/i18n/locales/en/priceCatalog'

/** The real texts. A text that does not exist fails the test. */
export const englishTexts = () => createI18n({
  legacy: false, locale: 'en', messages: { en: { ...common, ...dashboard, customUpstream, priceCatalog } as never },
  missing: (_, key) => { throw new Error('missing text: ' + key) }
})
