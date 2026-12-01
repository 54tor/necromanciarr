import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import { setLanguage } from '@/i18n'
import { installFakeApi, resetAppState } from '@/test/fakeApi'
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

async function finishRunningJob(finalState: 'done' | 'cancelled' = 'done'): Promise<void> {
  installFakeApi({ 'GET /api/jobs': () => [job({ id: 1, state: finalState })] })
  jobs.value = [job({ id: 1, state: 'running' })]
  let refresh: () => Promise<void> = async () => undefined
  const host = defineComponent({
    setup() {
      refresh = useJobs().refresh
      return () => null
    },
  })
  const wrapper = mount(host)
  await refresh()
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
    let stop: () => Promise<void> = async () => undefined
    const host = defineComponent({
      setup() {
        stop = useJobs().stop
        return () => null
      },
    })
    const wrapper = mount(host)

    await stop()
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
})
