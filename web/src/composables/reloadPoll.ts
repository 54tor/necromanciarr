import { api } from '@/api/endpoints'
import type { ConfigSnapshot } from '@/api/types'

const POLL_INTERVAL_MS = 1000
const POLL_MAX_ATTEMPTS = 15

/** Relit la configuration jusqu'à ce que le serveur rechargé réponde ; les échecs de la coupure sont ignorés. Rend l'arrêt. */
export function pollUntilReloaded(onSnapshot: (reloaded: ConfigSnapshot) => void): () => void {
  let attempts = 0
  let stopped = false
  let timer: ReturnType<typeof setTimeout> | undefined

  async function attempt(): Promise<void> {
    attempts += 1
    try {
      const reloaded = await api.getConfig()
      if (stopped) return
      onSnapshot(reloaded)
      if (!reloaded.reloadPending) return
    } catch {
      if (stopped) return
    }
    if (attempts < POLL_MAX_ATTEMPTS) timer = setTimeout(attempt, POLL_INTERVAL_MS)
  }

  timer = setTimeout(attempt, POLL_INTERVAL_MS)
  return () => {
    stopped = true
    clearTimeout(timer)
  }
}
