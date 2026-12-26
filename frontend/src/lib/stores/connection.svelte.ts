import {
  getCacheStats,
  getConnectionStatus,
  getCurrentQR,
  logout as apiLogout,
  onConnectionStatus,
  onContactEvent,
  onMessageEvent,
  onQREvent,
  onSyncEvent,
  reconnect as apiReconnect,
  requestNewQR as apiRequestNewQR,
  type CacheStats,
  type ConnectionStatus,
  type QRPayload,
} from '../api/wa'

class ConnectionStore {
  status = $state<ConnectionStatus>({ state: 'connecting' })
  qr = $state<QRPayload>({ event: 'idle' })
  stats = $state<CacheStats>({ chats: 0, messages: 0, contacts: 0 })
  lastSyncNote = $state<string>('')
  busy = $state(false)
  actionError = $state<string | null>(null)

  private statsTimer: ReturnType<typeof setTimeout> | null = null
  private statusRevision = 0
  private qrRevision = 0
  private statsInFlight = false

  init(): () => void {
    const offStatus = onConnectionStatus((next) => {
      this.statusRevision++
      this.status = next
      if (next.state === 'online') {
        this.actionError = null
        this.scheduleStatsRefresh()
      } else if (next.state === 'logged_out') {
        this.stats = { chats: 0, messages: 0, contacts: 0 }
        this.lastSyncNote = ''
      }
    })
    const offQR = onQREvent((next) => {
      this.qrRevision++
      this.qr = next
    })
    const offMsg = onMessageEvent(() => {
      this.scheduleStatsRefresh()
    })
    const offContact = onContactEvent(() => {
      this.scheduleStatsRefresh()
    })
    const offSync = onSyncEvent((evt) => {
      this.lastSyncNote = `${evt.syncType} (${evt.progress}%)`
      this.scheduleStatsRefresh()
    })

    void this.hydrate()

    return () => {
      if (this.statsTimer) {
        clearTimeout(this.statsTimer)
        this.statsTimer = null
      }
      offStatus()
      offQR()
      offMsg()
      offContact()
      offSync()
    }
  }

  private scheduleStatsRefresh(): void {
    if (this.statsTimer) return
    this.statsTimer = setTimeout(() => {
      this.statsTimer = null
      void this.refreshStats()
    }, 400)
  }

  private async hydrate(): Promise<void> {
    try {
      const revision = this.statusRevision
      const qrRev = this.qrRevision
      const [status, qr] = await Promise.all([
        getConnectionStatus(),
        getCurrentQR(),
      ])
      if (revision === this.statusRevision) this.status = status
      if (qrRev === this.qrRevision) this.qr = qr
      await this.refreshStats()
    } catch (err) {
      this.actionError = err instanceof Error ? err.message : String(err)
    }
  }

  async refreshStats(): Promise<void> {
    if (this.statsInFlight) return
    this.statsInFlight = true
    try {
      const revision = this.statusRevision
      const stats = await getCacheStats()
      if (revision === this.statusRevision && this.status.state !== 'logged_out') this.stats = stats
    } catch {
      // Cache may still be initializing during very early startup
    } finally {
      this.statsInFlight = false
    }
  }

  async requestNewQR(): Promise<void> {
    this.busy = true
    this.actionError = null
    this.qrRevision++
    this.qr = { event: 'idle' }
    try {
      await apiRequestNewQR()
    } catch (err) {
      this.actionError = err instanceof Error ? err.message : String(err)
    } finally {
      this.busy = false
    }
  }

  async reconnect(): Promise<void> {
    this.busy = true
    this.actionError = null
    try {
      await apiReconnect()
    } catch (err) {
      this.actionError = err instanceof Error ? err.message : String(err)
    } finally {
      this.busy = false
    }
  }

  async logout(): Promise<void> {
    this.busy = true
    this.actionError = null
    try {
      await apiLogout()
    } catch (err) {
      this.actionError = err instanceof Error ? err.message : String(err)
    } finally {
      this.busy = false
    }
  }
}

export const connection = new ConnectionStore()
