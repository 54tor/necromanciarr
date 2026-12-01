import { afterEach, describe, expect, it } from 'vitest'
import { setLanguage, t } from './i18n'

describe('document language', () => {
  afterEach(() => setLanguage('fr'))

  it('setLanguage_updatesTheHtmlLangAttribute', () => {
    setLanguage('en')
    const gotEnglish = document.documentElement.lang
    setLanguage('fr')
    const gotFrench = document.documentElement.lang

    expect(gotEnglish).toBe('en')
    expect(gotFrench).toBe('fr')
  })

  it.each([
    ['fr', 1, '1 avertissement'],
    ['fr', 3, '3 avertissements'],
    ['en', 1, '1 warning'],
    ['en', 3, '3 warnings'],
  ] as const)('pluralises warningsCount in %s for %i', (language, count, valueExpected) => {
    setLanguage(language)

    const valueObtained = t('dedupe.warningsCount', { count }, count)

    expect(valueObtained).toBe(valueExpected)
  })

  it.each([
    ['fr', 0, '0 recherche servie par le cache'],
    ['fr', 1, '1 recherche servie par le cache'],
    ['fr', 2, '2 recherches servies par le cache'],
    ['en', 0, '0 searches served from the cache'],
    ['en', 1, '1 search served from the cache'],
    ['en', 2, '2 searches served from the cache'],
  ] as const)('pluralises cachedSearches in %s for %i', (language, count, valueExpected) => {
    setLanguage(language)

    const valueObtained = t('stages.cachedSearches', { count }, count)

    expect(valueObtained).toBe(valueExpected)
  })
})
