import { computed, getCurrentScope, onScopeDispose, ref } from 'vue'
import { api } from '@/api/endpoints'
import type { ConfigSnapshot } from '@/api/types'
import { useApi } from '@/composables/useApi'
import { pollUntilReloaded } from '@/composables/reloadPoll'

/** useConfig garde la configuration relue : chaque écriture rend la vue entière, qui remplace la précédente. */
export function useConfig() {
  const { call, pending } = useApi()
  const snapshot = ref<ConfigSnapshot>()
  const loading = ref(false)
  const loadFailed = ref(false)
  const restartRequired = computed(() => snapshot.value?.restartRequired === true)
  const reloadStateUnknown = ref(false)
  const reloadPending = computed(
    () => snapshot.value?.reloadPending === true && !reloadStateUnknown.value,
  )
  const reloadError = computed(() => snapshot.value?.reloadError)

  async function load(): Promise<void> {
    loading.value = true
    const loaded = await call(() => api.getConfig())
    loading.value = false
    loadFailed.value = loaded === undefined
    if (loaded) {
      snapshot.value = loaded
      reloadStateUnknown.value = false
    }
  }

  let stopReloadPoll: (() => void) | undefined
  if (getCurrentScope()) onScopeDispose(() => stopReloadPoll?.())

  async function write(task: () => Promise<ConfigSnapshot>): Promise<boolean> {
    const written = await call(task)
    if (written) {
      snapshot.value = written
      reloadStateUnknown.value = false
      stopReloadPoll?.()
      if (written.reloadPending) {
        stopReloadPoll = pollUntilReloaded(
          (reloaded) => (snapshot.value = reloaded),
          () => (reloadStateUnknown.value = true),
        )
      }
    }
    return written !== undefined
  }

  return {
    snapshot,
    loading,
    loadFailed,
    pending,
    restartRequired,
    reloadPending,
    reloadStateUnknown,
    reloadError,
    load,
    saveSetting: (key: string, value: unknown) => write(() => api.putConfigSetting(key, value)),
    unsetSetting: (key: string) => write(() => api.unsetConfigSetting(key)),
    saveItem: (list: string, itemId: string, element: Record<string, unknown>) =>
      write(() => api.putConfigItem(list, itemId, element)),
    deleteItem: (list: string, itemId: string) => write(() => api.deleteConfigItem(list, itemId)),
    unsetItem: (list: string, itemId: string) => write(() => api.unsetConfigItem(list, itemId)),
  }
}
