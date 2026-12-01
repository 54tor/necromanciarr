import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import type { JobProgress } from '@/api/types'
import StageProgress from './StageProgress.vue'

function progress(overrides: Partial<JobProgress> = {}): JobProgress {
  return { done: 0, total: 0, processed: 0, skipped: 0, failed: 0, current: '', ...overrides }
}

describe('StageProgress', () => {
  it('StageProgress_showsTheBarAndItsValueWhenTheTotalIsKnown', () => {
    const wrapper = mount(StageProgress, {
      props: { progress: progress({ done: 25, total: 100 }) },
    })

    const bar = wrapper.find('[role="progressbar"]')

    expect(bar.attributes('aria-valuenow')).toBe('25')
    expect(bar.attributes('aria-valuemax')).toBe('100')
    expect(wrapper.text()).toContain('25 %')
  })

  it('StageProgress_clampsADoneAboveTheTotal', () => {
    const wrapper = mount(StageProgress, {
      props: { progress: progress({ done: 150, total: 100 }) },
    })

    expect(wrapper.find('[role="progressbar"]').attributes('aria-valuenow')).toBe('100')
    expect(wrapper.text()).toContain('100 %')
  })

  it('StageProgress_showsOnlyTheCountersWhenTheTotalIsUnknown', () => {
    const wrapper = mount(StageProgress, {
      props: { progress: progress({ processed: 3, skipped: 1, failed: 0 }) },
    })

    expect(wrapper.find('[role="progressbar"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('NaN')
    expect(wrapper.text()).toContain('3 traités · 1 ignoré · 0 échec')
  })

  it('StageProgress_pluralisesTheCounters', () => {
    const wrapper = mount(StageProgress, {
      props: { progress: progress({ processed: 1, skipped: 2, failed: 2 }) },
    })

    expect(wrapper.text()).toContain('1 traité · 2 ignorés · 2 échecs')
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
