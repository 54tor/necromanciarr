import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import type { JobProgress } from '@/api/types'
import { setLanguage } from '@/i18n'
import StageProgress from './StageProgress.vue'

function progress(overrides: Partial<JobProgress> = {}): JobProgress {
  return { done: 0, total: 0, processed: 0, skipped: 0, failed: 0, current: '', ...overrides }
}

describe('StageProgress', () => {
  afterEach(() => setLanguage('fr'))

  it('StageProgress_showsTheBarAndItsValueWhenTheTotalIsKnown', () => {
    const wrapper = mount(StageProgress, {
      props: { progress: progress({ done: 10, total: 40 }) },
    })

    const bar = wrapper.find('[role="progressbar"]')

    expect(bar.attributes('aria-valuenow')).toBe('10')
    expect(bar.attributes('aria-valuemax')).toBe('40')
    expect(wrapper.text()).toContain('25 %')
  })

  it('StageProgress_hidesTheVisiblePercentFromAssistiveTechnologies', () => {
    const wrapper = mount(StageProgress, {
      props: { progress: progress({ done: 10, total: 40 }) },
    })

    const valeurObtenue = wrapper.find('[data-testid="progress-percent"]').attributes('aria-hidden')

    expect(valeurObtenue).toBe('true')
  })

  it('StageProgress_clampsADoneAboveTheTotal', () => {
    const wrapper = mount(StageProgress, {
      props: { progress: progress({ done: 150, total: 40 }) },
    })

    expect(wrapper.find('[role="progressbar"]').attributes('aria-valuenow')).toBe('40')
    expect(wrapper.text()).toContain('100 %')
  })

  it('StageProgress_showsOnlyTheCountersWhenTheTotalIsUnknown', () => {
    const wrapper = mount(StageProgress, {
      props: { progress: progress({ processed: 3, skipped: 1, failed: 0 }) },
    })

    expect(wrapper.find('[role="progressbar"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('NaN')
    expect(wrapper.findAll('p')[0]!.text()).toBe('3 traités · 1 ignoré · 0 échec')
  })

  it.each([
    ['fr', 0, '0 traité · 0 ignoré · 0 échec'],
    ['fr', 1, '1 traité · 1 ignoré · 1 échec'],
    ['fr', 2, '2 traités · 2 ignorés · 2 échecs'],
    ['en', 0, '0 processed · 0 skipped · 0 failures'],
    ['en', 1, '1 processed · 1 skipped · 1 failure'],
    ['en', 2, '2 processed · 2 skipped · 2 failures'],
  ] as const)('StageProgress_pluralisesTheCountersIn%sFor%i', (language, count, valeurAttendue) => {
    setLanguage(language)
    const wrapper = mount(StageProgress, {
      props: { progress: progress({ processed: count, skipped: count, failed: count }) },
    })

    const valeurObtenue = wrapper.findAll('p')[0]!.text()

    expect(valeurObtenue).toBe(valeurAttendue)
  })

  it('StageProgress_showsTheCurrentItemTruncatedWithItsFullTextInATitle', () => {
    const wrapper = mount(StageProgress, {
      props: { progress: progress({ current: 'Film <b>X</b>.mkv' }) },
    })

    const current = wrapper.find('[data-testid="progress-current"]')

    expect(current.text()).toBe('Film <b>X</b>.mkv')
    expect(current.attributes('title')).toBe('Film <b>X</b>.mkv')
    expect(current.classes()).toContain('truncate')
    expect(current.find('b').exists()).toBe(false)
  })

  it('StageProgress_omitsTheCurrentItemWhenEmpty', () => {
    const wrapper = mount(StageProgress, { props: { progress: progress() } })

    expect(wrapper.find('[data-testid="progress-current"]').exists()).toBe(false)
  })

  it('StageProgress_rendersNothingWithoutProgress', () => {
    const wrapper = mount(StageProgress, { props: { progress: undefined } })

    expect(wrapper.html()).toBe('<!--v-if-->')
  })
})
