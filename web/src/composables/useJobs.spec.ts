import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import { setLanguage } from '@/i18n'
import { failure, installFakeApi, resetAppState } from '@/test/fakeApi'
import { job } from '@/test/fixtures'
import { jobs, useJobs } from './useJobs'

const toastSuccess = vi.fn()
const toastInfo = vi.fn()
const toastError = vi.fn()
vi.mock('vue-sonner', () => ({
  toast: {
    error: (message: string) => toastError(message),
    success: (message: string) => toastSuccess(message),
    info: (message: string) => toastInfo(message),
  },
}))

function mountUseJobs() {
  let composable: ReturnType<typeof useJobs> | undefined
  const host = defineComponent({
    setup() {
      composable = useJobs()
      return () => null
    },
  })
  const wrapper = mount(host)
  return { wrapper, jobsApi: composable as ReturnType<typeof useJobs> }
}

async function finishRunningJob(finalState: 'done' | 'cancelled' = 'done'): Promise<void> {
  installFakeApi({ 'GET /api/jobs': () => [job({ id: 1, state: finalState })] })
  jobs.value = [job({ id: 1, state: 'running' })]
  const { wrapper, jobsApi } = mountUseJobs()
  await jobsApi.refresh()
  await flushPromises()
  wrapper.unmount()
}

describe('useJobs finished toast', () => {
  beforeEach(() => {
    resetAppState()
    toastSuccess.mockClear()
  })
  afterEach(() => vi.unstubAllGlobals())

  it('announces a finished job in French', async () => {
    await finishRunningJob()

    expect(toastSuccess).toHaveBeenCalledWith('Tâche terminée.')
  })

  it('announces a finished job in English', async () => {
    setLanguage('en')

    await finishRunningJob()

    expect(toastSuccess).toHaveBeenCalledWith('Task done.')
  })
})

describe('useJobs stop', () => {
  beforeEach(() => {
    resetAppState()
    toastInfo.mockClear()
    toastError.mockClear()
  })
  afterEach(() => vi.unstubAllGlobals())

  it('useJobs_stopCancelsTheRunningJobThenRefreshesTheJobs', async () => {
    const calls = installFakeApi({
      'GET /api/jobs': () => [job({ id: 4, state: 'cancelled' })],
      'POST /api/jobs/{id}/cancel': () => job({ id: 4, state: 'cancelled' }),
    })
    jobs.value = [job({ id: 4, state: 'running' })]
    const { wrapper, jobsApi } = mountUseJobs()

    await jobsApi.stop()
    await flushPromises()
    wrapper.unmount()

    const pathsObtenus = calls.map((call) => call.path)
    expect(pathsObtenus).toEqual(['/api/jobs/4/cancel', '/api/jobs'])
  })

  it('useJobs_announcesACancelledJobAsInfoNotAsError', async () => {
    await finishRunningJob('cancelled')

    expect(toastInfo).toHaveBeenCalledWith('Tâche arrêtée.')
    expect(toastError).not.toHaveBeenCalled()
  })

  it('useJobs_stopShowsTheLocalizedErrorAndStillRefreshesWhenTheJobIsNotRunning', async () => {
    const calls = installFakeApi({
      'GET /api/jobs': () => [job({ id: 4, state: 'done' })],
      'POST /api/jobs/{id}/cancel': () => failure(409, 'job_not_running'),
    })
    jobs.value = [job({ id: 4, state: 'running' })]
    const { wrapper, jobsApi } = mountUseJobs()

    await jobsApi.stop()
    await flushPromises()
    wrapper.unmount()

    const messageAttendu = 'Ce job n’est plus en cours.'
    expect(toastError).toHaveBeenCalledWith(messageAttendu)
    expect(calls.map((call) => call.path)).toContain('/api/jobs')
  })

  it('useJobs_stoppingStaysTrueUntilTheCancelRequestEnds', async () => {
    let release: () => void = () => undefined
    installFakeApi({
      'GET /api/jobs': () => [job({ id: 4, state: 'cancelled' })],
      'POST /api/jobs/{id}/cancel': () => job({ id: 4, state: 'cancelled' }),
    })
    const answerNow = globalThis.fetch
    vi.stubGlobal(
      'fetch',
      (input: string, init?: RequestInit) =>
        new Promise((resolve) => {
          const answer = () => resolve(answerNow(input, init))
          if (input.endsWith('/cancel')) release = answer
          else answer()
        }),
    )
    jobs.value = [job({ id: 4, state: 'running' })]
    const { wrapper, jobsApi } = mountUseJobs()

    const stopPromise = jobsApi.stop()
    await flushPromises()
    const stoppingPendant = jobsApi.stopping.value
    release()
    await stopPromise
    wrapper.unmount()

    expect(stoppingPendant).toBe(true)
    expect(jobsApi.stopping.value).toBe(false)
  })
})
