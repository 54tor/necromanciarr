import { api } from '@/api/endpoints'
import type { ConfigSnapshot } from '@/api/types'

const POLL_INTERVAL_MS = 1000
const POLL_MAX_INTERVAL_MS = 5000
const POLL_MAX_CONSECUTIVE_FAILURES = 15

/**
 * Relit la configuration tant que le serveur répond reloadPending (job long : intervalle doublé jusqu'à 5 s) ; seuls
 * les échecs consécutifs sont plafonnés, puis onLost signale un état inconnu. Rend l'arrêt.
 */
export function pollUntilReloaded(
  onSnapshot: (reloaded: ConfigSnapshot) => void,
  onLost: () => void,
): () => void {
  let consecutiveFailures = 0
  let pendingInterval = POLL_INTERVAL_MS
  let stopped = false
  let timer: ReturnType<typeof setTimeout> | undefined

  async function attempt(): Promise<void> {
    let nextDelay = POLL_INTERVAL_MS
    try {
      const reloaded = await api.getConfig()
      if (stopped) return
      onSnapshot(reloaded)
      if (!reloaded.reloadPending) return
      consecutiveFailures = 0
      pendingInterval = Math.min(pendingInterval * 2, POLL_MAX_INTERVAL_MS)
      nextDelay = pendingInterval
    } catch {
      if (stopped) return
      consecutiveFailures += 1
      if (consecutiveFailures >= POLL_MAX_CONSECUTIVE_FAILURES) {
        onLost()
        return
      }
    }
    timer = setTimeout(attempt, nextDelay)
  }

  timer = setTimeout(attempt, POLL_INTERVAL_MS)
  return () => {
    stopped = true
    clearTimeout(timer)
  }
}
