import { main, media } from '../../../wailsjs/go/models'
import { clearMediaCache, getMediaCacheStats, getSettings, onSettingsChanged, updateSettings } from '../api/wa'

export type ThemeId = 'dark' | 'light' | 'claude-light' | 'claude-dark'

const VALID_THEMES: ReadonlySet<string> = new Set(['dark', 'light', 'claude-light', 'claude-dark'])

class SettingsStore {
  theme = $state<ThemeId>('dark')
  notificationsEnabled = $state(true)
  startMinimized = $state(false)
  cacheMaxMB = $state(250)
  linkPreviews = $state(false)

  cacheStats = $state<media.CacheStats>({ usedBytes: 0, maxBytes: 250 * 1024 * 1024, fileCount: 0 })
  saving = $state(false)
  clearing = $state(false)
  error = $state<string | null>(null)

  init(): () => void {
    const offChanged = onSettingsChanged((s) => {
      this.apply(s)
    })
    void (async () => {
      try {
        const s = await getSettings()
        this.apply(s)
      } catch {
        // Ignore outside Wails runtime
      }
    })()
    return offChanged
  }

  private apply(s: main.AppSettings): void {
    this.theme = VALID_THEMES.has(s.theme) ? (s.theme as ThemeId) : 'dark'
    this.notificationsEnabled = s.notificationsEnabled
    this.startMinimized = s.startMinimized
    this.cacheMaxMB = s.cacheMaxMB || 250
    this.linkPreviews = s.linkPreviews
    document.documentElement.dataset.theme = this.theme
  }

  async save(patch: Partial<main.AppSettings>): Promise<void> {
    this.saving = true
    this.error = null
    try {
      const next = main.AppSettings.createFrom({
        theme: patch.theme ?? this.theme,
        notificationsEnabled: patch.notificationsEnabled ?? this.notificationsEnabled,
        startMinimized: patch.startMinimized ?? this.startMinimized,
        cacheMaxMB: patch.cacheMaxMB ?? this.cacheMaxMB,
        linkPreviews: patch.linkPreviews ?? this.linkPreviews,
      })
      const saved = await updateSettings(next)
      this.apply(saved)
      await this.refreshCacheStats()
    } catch (err) {
      this.error = err instanceof Error ? err.message : String(err)
    } finally {
      this.saving = false
    }
  }

  async refreshCacheStats(): Promise<void> {
    try {
      this.cacheStats = await getMediaCacheStats()
    } catch {
      // Ignore while initializing
    }
  }

  async clearCache(): Promise<void> {
    this.clearing = true
    this.error = null
    try {
      this.cacheStats = await clearMediaCache()
    } catch (err) {
      this.error = err instanceof Error ? err.message : String(err)
    } finally {
      this.clearing = false
    }
  }
}

export const settingsStore = new SettingsStore()
