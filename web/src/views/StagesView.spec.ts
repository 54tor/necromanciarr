import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { failure, installFakeApi, resetAppState } from '@/test/fakeApi'
import { job } from '@/test/fixtures'
import { stubViewport } from '@/test/viewport'
import StagesView from './StagesView.vue'

const toastError = vi.fn()
vi.mock('vue-sonner', () => ({
  toast: { error: (message: string) => toastError(message), success: vi.fn() },
}))

const verifyResult = {
  stage: 'verify',
  processed: 4,
  skipped: 1,
  failed: 0,
  verified: 3,
  partial_annex: 1,
  partial_pack: 0,
  conflicts: 2,
  proposals_created: 6,
  candidates_created: 0,
  candidates_updated: 0,
  candidates_unchanged: 0,
  candidates_stale: 0,
  resumed: 0,
  linked: 0,
  seeded: 0,
  seeded_paused_incomplete: 0,
}

describe('StagesView', () => {
  beforeEach(() => {
    resetAppState()
    stubViewport(1280)
    vi.useFakeTimers()
    toastError.mockClear()
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('StagesView_pollsJobsAndStopsOnUnmount', async () => {
    const calls = installFakeApi({ 'GET /api/jobs': () => [job({ id: 1 })] })
    const wrapper = mount(StagesView)
    await flushPromises()
    const countJobCalls = () => calls.filter((call) => call.path === '/api/jobs').length
    const afterMount = countJobCalls()

    await vi.advanceTimersByTimeAsync(2000)
    expect(countJobCalls()).toBe(afterMount + 1)
    await vi.advanceTimersByTimeAsync(4000)
    expect(countJobCalls()).toBe(afterMount + 3)

    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(10_000)
    expect(countJobCalls()).toBe(afterMount + 3)
  })

  it('StagesView_doesNotPollWhenNoJobRuns', async () => {
    const calls = installFakeApi({
      'GET /api/jobs': () => [job({ id: 1, state: 'done', finished_at: '2026-01-01T10:01:00Z' })],
    })
    mount(StagesView)
    await flushPromises()
    const afterMount = calls.length

    await vi.advanceTimersByTimeAsync(10_000)

    expect(calls.length).toBe(afterMount)
  })

  it('StagesView_disablesRunButtonsWhileAJobRuns', async () => {
    installFakeApi({ 'GET /api/jobs': () => [job()] })
    const wrapper = mount(StagesView)
    await flushPromises()

    const runButtons = wrapper.findAll('button[data-action="run"]')

    expect(runButtons).toHaveLength(5)
    for (const runButton of runButtons) expect(runButton.attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-testid="job-state"]').text()).toContain('Une étape est en cours')
    expect(wrapper.find('[data-testid="job-state"]').attributes('aria-live')).toBe('polite')
  })

  it('StagesView_runsAStageThenShowsItsCountersWhenTheJobEnds', async () => {
    let finished = false
    const calls = installFakeApi({
      'GET /api/jobs': () =>
        finished ? [job({ id: 4, state: 'done', result: verifyResult })] : [],
      'POST /api/stages/{stage}/run': () => job({ id: 4 }),
    })
    const wrapper = mount(StagesView)
    await flushPromises()

    await wrapper.find('button[data-stage="verify"]').trigger('click')
    await flushPromises()
    expect(calls.at(-1)).toMatchObject({ method: 'POST', path: '/api/stages/verify/run', body: {} })
    expect(wrapper.find('button[data-stage="scan"]').attributes('disabled')).toBeDefined()

    finished = true
    await vi.advanceTimersByTimeAsync(2000)
    await flushPromises()

    expect(wrapper.find('button[data-stage="scan"]').attributes('disabled')).toBeUndefined()
    expect(wrapper.text()).toContain('conflits')
    expect(wrapper.text()).toContain('propositions créées')
  })

  describe('verify mode selector', () => {
    const configWithVerifyMode = (value: string) => ({
      settings: {
        verifyMode: { value, origin: 'default', locked: false, secret: false, set: true },
      },
      lists: {},
      orphans: [],
      restartRequired: false,
      reloadPending: false,
    })

    it('StagesView_preselectsTheVerifyModeSetting', async () => {
      installFakeApi({ 'GET /api/jobs': [], 'GET /api/config': configWithVerifyMode('full') })
      const wrapper = mount(StagesView)
      await flushPromises()

      const select = wrapper.get<HTMLSelectElement>('[data-testid="verify-mode"]')
      expect(select.element.value).toBe('full')
      expect(Array.from(select.element.options).map((option) => option.value)).toEqual([
        'fast',
        'full',
      ])
    })

    it('StagesView_labelsTheVerifyModeSelectorForAssistiveTechnology', async () => {
      installFakeApi({ 'GET /api/jobs': [], 'GET /api/config': configWithVerifyMode('fast') })
      const wrapper = mount(StagesView)
      await flushPromises()

      const select = wrapper.get('[data-testid="verify-mode"]')
      const label = wrapper.get(`label[for="${select.attributes('id')}"]`)
      expect(label.text()).not.toBe('')
    })

    it('StagesView_sendsTheSelectedVerifyModeWhenVerifyStarts', async () => {
      const calls = installFakeApi({
        'GET /api/jobs': [],
        'GET /api/config': configWithVerifyMode('fast'),
        'POST /api/stages/{stage}/run': () => job({ id: 5 }),
      })
      const wrapper = mount(StagesView)
      await flushPromises()

      await wrapper.get('[data-testid="verify-mode"]').setValue('full')
      await wrapper.get('button[data-stage="verify"]').trigger('click')
      await flushPromises()

      const lastCall = calls.at(-1)
      expect(lastCall?.path).toBe('/api/stages/verify/run')
      expect(lastCall?.query.get('mode')).toBe('full')
    })

    it('StagesView_sendsNoModeWhenTheSelectorIsUntouched', async () => {
      const calls = installFakeApi({
        'GET /api/jobs': [],
        'GET /api/config': configWithVerifyMode('full'),
        'POST /api/stages/{stage}/run': () => job({ id: 5 }),
      })
      const wrapper = mount(StagesView)
      await flushPromises()

      await wrapper.get('button[data-stage="verify"]').trigger('click')
      await flushPromises()

      expect(calls.at(-1)?.query.has('mode')).toBe(false)
    })

    it('StagesView_keepsTheChosenModeWhenTheSettingLoadsLate', async () => {
      let releaseConfig: () => void = () => undefined
      const gate = new Promise<void>((resolve) => (releaseConfig = resolve))
      const calls = installFakeApi({
        'GET /api/jobs': [],
        'GET /api/config': configWithVerifyMode('fast'),
        'POST /api/stages/{stage}/run': () => job({ id: 5 }),
      })
      const baseFetch = globalThis.fetch
      vi.stubGlobal('fetch', async (input: string, init?: RequestInit) => {
        if (input.includes('/api/config')) await gate
        return baseFetch(input, init)
      })
      const wrapper = mount(StagesView)
      await flushPromises()

      await wrapper.get('[data-testid="verify-mode"]').setValue('full')
      releaseConfig()
      await flushPromises()
      await wrapper.get('button[data-stage="verify"]').trigger('click')
      await flushPromises()

      expect(wrapper.get<HTMLSelectElement>('[data-testid="verify-mode"]').element.value).toBe(
        'full',
      )
      expect(calls.at(-1)?.query.get('mode')).toBe('full')
    })

    it('StagesView_fallsBackToFastAndSendsNoModeWhenTheSettingCannotBeRead', async () => {
      const calls = installFakeApi({
        'GET /api/jobs': [],
        'GET /api/config': () => failure(500, 'internal'),
        'POST /api/stages/{stage}/run': () => job({ id: 5 }),
      })
      const wrapper = mount(StagesView)
      await flushPromises()

      await wrapper.get('button[data-stage="verify"]').trigger('click')
      await flushPromises()

      expect(wrapper.get<HTMLSelectElement>('[data-testid="verify-mode"]').element.value).toBe(
        'fast',
      )
      expect(calls.at(-1)?.query.has('mode')).toBe(false)
    })

    it('StagesView_doesNotSendAModeForTheOtherStages', async () => {
      const calls = installFakeApi({
        'GET /api/jobs': [],
        'GET /api/config': configWithVerifyMode('fast'),
        'POST /api/stages/{stage}/run': () => job({ id: 5 }),
      })
      const wrapper = mount(StagesView)
      await flushPromises()

      await wrapper.get('[data-testid="verify-mode"]').setValue('full')
      await wrapper.get('button[data-stage="scan"]').trigger('click')
      await flushPromises()

      expect(calls.at(-1)?.path).toBe('/api/stages/scan/run')
      expect(calls.at(-1)?.query.has('mode')).toBe(false)
    })
  })

  it('StagesView_explainsA409StageRunning', async () => {
    installFakeApi({
      'GET /api/jobs': [],
      'POST /api/stages/{stage}/run': () => failure(409, 'stage_running'),
    })
    const wrapper = mount(StagesView)
    await flushPromises()

    await wrapper.find('button[data-stage="scan"]').trigger('click')
    await flushPromises()

    expect(toastError).toHaveBeenCalledWith('Une étape est déjà en cours.')
  })

  it('StagesView_disablesRunButtonsDuringTheInFlightPost', async () => {
    let release: () => void = () => undefined
    const gate = new Promise<void>((resolve) => (release = resolve))
    const calls = installFakeApi({ 'GET /api/jobs': [] })
    const baseFetch = globalThis.fetch
    vi.stubGlobal('fetch', async (input: string, init?: RequestInit) => {
      if (init?.method === 'POST') await gate
      return baseFetch(input, init)
    })
    const wrapper = mount(StagesView)
    await flushPromises()

    await wrapper.find('button[data-stage="scan"]').trigger('click')
    await flushPromises()

    for (const runButton of wrapper.findAll('button[data-action="run"]')) {
      expect(runButton.attributes('disabled')).toBeDefined()
    }
    release()
    await flushPromises()
    expect(calls.length).toBeGreaterThan(0)
  })

  it('StagesView_showsAnUnreachableStateAfterThreeFailedPolls', async () => {
    let answered = 0
    installFakeApi({
      'GET /api/jobs': () => {
        answered += 1
        return answered === 1 ? [job()] : failure(500, 'failure')
      },
    })
    const wrapper = mount(StagesView)
    await flushPromises()
    expect(wrapper.find('[data-testid="unreachable"]').exists()).toBe(false)

    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()

    expect(wrapper.find('[data-testid="unreachable"]').text()).toContain('Serveur injoignable')
    expect(wrapper.find('[data-testid="job-state"]').text()).not.toContain('en cours')
  })

  it('StagesView_sortsJobsByStartDescendingByDefault', async () => {
    installFakeApi({
      'GET /api/jobs': () => [
        job({ id: 1, state: 'done', started_at: '2026-01-01T10:00:00Z' }),
        job({ id: 3, state: 'done', started_at: '2026-01-03T10:00:00Z' }),
        job({ id: 2, state: 'done', started_at: '2026-01-02T10:00:00Z' }),
      ],
    })
    const wrapper = mount(StagesView)
    await flushPromises()

    const gotOrder = wrapper.findAll('tbody tr').map((row) => row.attributes('data-row-key'))

    expect(gotOrder).toEqual(['3', '2', '1'])
    expect(wrapper.find('th[aria-sort="descending"]').text()).toContain('Début')
  })

  it('StagesView_showsTranslatedReasonLabelsInTheSummary', async () => {
    installFakeApi({
      'GET /api/jobs': () => [
        job({
          id: 5,
          state: 'done',
          result: {
            ...verifyResult,
            reasons: { no_candidate: 2, odd_reason: 1 },
            reason_labels: { no_candidate: 'aucun candidat trouvé' },
          },
        }),
      ],
    })
    const wrapper = mount(StagesView)
    await flushPromises()

    const gotSummary = wrapper.get('[data-row-key="5"]').text()

    expect(gotSummary).toContain('aucun candidat trouvé : 2')
    expect(gotSummary).toContain('odd_reason : 1')
    expect(gotSummary).not.toContain('no_candidate')
  })

  it('StagesView_opensTheFullResultFromTheRow', async () => {
    installFakeApi({
      'GET /api/jobs': () => [job({ id: 5, state: 'done', result: verifyResult })],
    })
    const wrapper = mount(StagesView, { attachTo: document.body })
    await flushPromises()

    await wrapper.get('[data-row-key="5"] button[data-testid="job-result"]').trigger('click')
    await flushPromises()

    const gotDialog = document.body.querySelector('[role="dialog"]')?.textContent ?? ''
    expect(gotDialog).toContain('Vérification')
    expect(gotDialog).toMatch(/complets : 3/)
    expect(gotDialog).toMatch(/packs partiels : 0/)
    wrapper.unmount()
    document.body.innerHTML = ''
  })

  it('StagesView_putsTheStageButtonsInTheToolbar', async () => {
    installFakeApi({ 'GET /api/jobs': [] })
    const wrapper = mount(StagesView)
    await flushPromises()

    const gotButtons = wrapper.findAll('[role="group"] button[data-action="run"]')

    expect(gotButtons.map((button) => button.attributes('data-stage'))).toEqual([
      'scan',
      'match',
      'verify',
      'link',
      'seed',
    ])
    expect(gotButtons.every((button) => button.attributes('data-scope') === 'toolbar')).toBe(true)
    expect(wrapper.find('h2').exists()).toBe(false)
  })

  it('StagesView_summarisesFailedAndRunningJobsAndShowsWarningsInTheResult', async () => {
    installFakeApi({
      'GET /api/jobs': () => [
        job({ id: 1, state: 'failed', error: { code: 'stage_running', message: 'raw' } }),
        job({ id: 2, state: 'running' }),
        job({
          id: 3,
          state: 'done',
          result: {
            ...verifyResult,
            verified: 0,
            warnings: [{ code: 'w', text: 'avis du serveur' }],
          },
        }),
      ],
    })
    const wrapper = mount(StagesView, { attachTo: document.body })
    await flushPromises()

    expect(wrapper.get('[data-row-key="1"]').text()).toContain('Une étape est déjà en cours.')
    expect(wrapper.get('[data-row-key="2"]').text()).toContain('—')
    await wrapper.get('[data-row-key="3"] button[data-testid="job-result"]').trigger('click')
    await flushPromises()
    expect(document.body.textContent).toContain('avis du serveur')
    document.body.querySelector<HTMLButtonElement>('[role="dialog"] button.border')?.click()
    await flushPromises()
    await wrapper.get('[data-row-key="2"] button[data-testid="job-result"]').trigger('click')
    await flushPromises()
    expect(document.body.textContent).toContain('Ce job n’a pas de résultat d’étape.')
    wrapper.unmount()
    document.body.innerHTML = ''
  })

  it('StagesView_neverShowsTheRawRunActionName', async () => {
    installFakeApi({
      'GET /api/jobs': () => [
        job({ id: 1, state: 'failed', error: { code: 'failure', message: 'x' } }),
        job({ id: 2, state: 'running' }),
      ],
    })
    const wrapper = mount(StagesView)
    await flushPromises()

    expect(wrapper.get('[data-row-key="1"]').text()).not.toMatch(/\brun\b/)
    expect(wrapper.get('[data-row-key="1"]').text()).toContain('Étape')
    expect(wrapper.get('[data-testid="job-state"]').text()).not.toMatch(/\brun\b/)
  })

  it('StagesView_showsTheProgressOfTheRunningJobAndFollowsTheNextPoll', async () => {
    let done = 10
    installFakeApi({
      'GET /api/jobs': () => [
        job({
          progress: { done, total: 40, processed: done, skipped: 0, failed: 0, current: 'a.mkv' },
        }),
      ],
    })
    const wrapper = mount(StagesView)
    await flushPromises()
    const valueNow = () => wrapper.find('[role="progressbar"]').attributes('aria-valuenow')
    expect(valueNow()).toBe('10')

    done = 30
    await vi.advanceTimersByTimeAsync(2000)
    await flushPromises()

    expect(valueNow()).toBe('30')
  })

  it('StagesView_hidesTheStaleProgressWhenTheServerIsUnreachable', async () => {
    let answered = 0
    installFakeApi({
      'GET /api/jobs': () => {
        answered += 1
        if (answered > 1) return failure(500, 'failure')
        return [
          job({
            progress: {
              done: 10,
              total: 40,
              processed: 10,
              skipped: 0,
              failed: 0,
              current: 'a.mkv',
            },
          }),
        ]
      },
    })
    const wrapper = mount(StagesView)
    await flushPromises()
    expect(wrapper.find('[data-testid="stage-progress"]').exists()).toBe(true)

    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()

    const valeurObtenue = wrapper.find('[data-testid="stage-progress"]').exists()
    expect(wrapper.find('[data-testid="unreachable"]').exists()).toBe(true)
    expect(valeurObtenue).toBe(false)
  })

  it('StagesView_showsNoProgressBarForAFinishedJob', async () => {
    installFakeApi({
      'GET /api/jobs': () => [
        job({
          state: 'done',
          finished_at: '2026-01-01T10:01:00Z',
          progress: { done: 40, total: 40, processed: 40, skipped: 0, failed: 0, current: '' },
        }),
      ],
    })
    const wrapper = mount(StagesView)
    await flushPromises()

    expect(wrapper.find('[role="progressbar"]').exists()).toBe(false)
  })

  it('StagesView_refreshButtonRunsTheMatchStageWithTheRefreshFlag', async () => {
    const calls = installFakeApi({
      'GET /api/jobs': [],
      'POST /api/stages/{stage}/run': () => job({ id: 8 }),
    })
    const wrapper = mount(StagesView)
    await flushPromises()

    await wrapper.find('button[data-action="refresh-searches"]').trigger('click')
    await flushPromises()

    const callObtained = calls.at(-1)
    expect(callObtained?.path).toBe('/api/stages/match/run')
    expect(callObtained?.query.get('refresh')).toBe('1')
  })

  it('StagesView_disablesTheRefreshButtonWhileAJobRuns', async () => {
    installFakeApi({ 'GET /api/jobs': () => [job()] })
    const wrapper = mount(StagesView)
    await flushPromises()

    const refreshButton = wrapper.find('button[data-action="refresh-searches"]')

    expect(refreshButton.attributes('disabled')).toBeDefined()
    expect(refreshButton.attributes('title')).toContain('7 jours')
  })

  it('StagesView_explainsARejectedRefreshStart', async () => {
    installFakeApi({
      'GET /api/jobs': [],
      'POST /api/stages/{stage}/run': () => failure(409, 'stage_running'),
    })
    const wrapper = mount(StagesView)
    await flushPromises()

    await wrapper.find('button[data-action="refresh-searches"]').trigger('click')
    await flushPromises()

    expect(toastError).toHaveBeenCalledWith('Une étape est déjà en cours.')
  })

  it.each([
    [1, '1 recherche servie par le cache'],
    [3, '3 recherches servies par le cache'],
  ])('StagesView_summaryShowsCachedSearches_%i', async (cachedSearches, valueExpected) => {
    installFakeApi({
      'GET /api/jobs': () => [
        job({
          id: 6,
          state: 'done',
          result: { ...verifyResult, stage: 'match', cached_searches: cachedSearches },
        }),
      ],
    })
    const wrapper = mount(StagesView)
    await flushPromises()

    expect(wrapper.find('tbody tr').text()).toContain(valueExpected)
  })

  it('StagesView_summaryOmitsCachedSearchesWhenZero', async () => {
    installFakeApi({
      'GET /api/jobs': () => [
        job({ id: 7, state: 'done', result: { ...verifyResult, stage: 'match' } }),
      ],
    })
    const wrapper = mount(StagesView)
    await flushPromises()

    expect(wrapper.find('tbody tr').text()).not.toContain('cache')
  })

  it('StagesView_showsTheStopButtonOnlyWhileAJobRuns', async () => {
    installFakeApi({ 'GET /api/jobs': () => [job({ id: 2, state: 'done' })] })
    const idleWrapper = mount(StagesView)
    await flushPromises()

    expect(idleWrapper.find('button[data-action="stop-job"]').exists()).toBe(false)

    installFakeApi({ 'GET /api/jobs': () => [job({ id: 3 })] })
    const runningWrapper = mount(StagesView)
    await flushPromises()

    expect(runningWrapper.find('button[data-action="stop-job"]').exists()).toBe(true)
  })

  it('StagesView_stopButtonCancelsTheRunningJobAfterConfirmation', async () => {
    const calls = installFakeApi({
      'GET /api/jobs': () => [job({ id: 3 })],
      'POST /api/jobs/{id}/cancel': () => job({ id: 3, state: 'cancelled' }),
    })
    const wrapper = mount(StagesView, { attachTo: document.body })
    await flushPromises()

    await wrapper.find('button[data-action="stop-job"]').trigger('click')
    await flushPromises()
    expect(calls.some((call) => call.path === '/api/jobs/3/cancel')).toBe(false)
    document.body
      .querySelector<HTMLButtonElement>('[data-testid="confirm-dialog-confirm"]')
      ?.click()
    await flushPromises()
    wrapper.unmount()

    expect(calls.some((call) => call.path === '/api/jobs/3/cancel')).toBe(true)
  })

  it('StagesView_showsACancelledJobAsStoppedWithANeutralTone', async () => {
    installFakeApi({ 'GET /api/jobs': () => [job({ id: 5, state: 'cancelled' })] })
    const wrapper = mount(StagesView)
    await flushPromises()

    const pill = wrapper.find('[data-tone="muted"]')

    expect(pill.text()).toContain('Arrêté')
  })

  it('StagesView_disablesTheStopButtonWhileTheCancelRequestIsInFlight', async () => {
    installFakeApi({
      'GET /api/jobs': () => [job({ id: 3 })],
      'POST /api/jobs/{id}/cancel': () => job({ id: 3, state: 'cancelled' }),
    })
    const answerNow = globalThis.fetch
    vi.stubGlobal('fetch', (input: string, init?: RequestInit) =>
      input.endsWith('/cancel') ? new Promise(() => undefined) : answerNow(input, init),
    )
    const wrapper = mount(StagesView, { attachTo: document.body })
    await flushPromises()
    await wrapper.find('button[data-action="stop-job"]').trigger('click')
    await flushPromises()
    document.body
      .querySelector<HTMLButtonElement>('[data-testid="confirm-dialog-confirm"]')
      ?.click()
    await flushPromises()

    const stopButton = wrapper.find('button[data-action="stop-job"]')
    wrapper.unmount()

    expect(stopButton.attributes('disabled')).toBeDefined()
  })
})
