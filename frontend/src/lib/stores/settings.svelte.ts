import { main, media } from '../../../wailsjs/go/models'
import { clearMediaCache, getMediaCacheStats, getSettings, updateSettings } from '../api/wa'

export type ThemeId = 'dark' | 'light' | 'claude-light' | 'claude-dark'

const VALID_THEMES: ReadonlySet<string> = new Set(['dark', 'light', 'claude-light', 'claude-dark'])

class SettingsStore {
  theme = $state<ThemeId>('dark')
  notificationsEnabled = $state(true)
  startMinimized = $state(false)
  cacheMaxMB = $state(250)

  cacheStats = $state<media.CacheStats>({ usedBytes: 0, maxBytes: 250 * 1024 * 1024, fileCount: 0 })
  saving = $state(false)
  clearing = $state(false)

  async init(): Promise<void> {
    try {
      const s = await getSettings()
      this.apply(s)
    } catch {
      // Ignore outside Wails runtime
    }
  }

  private apply(s: main.AppSettings): void {
    this.theme = VALID_THEMES.has(s.theme) ? (s.theme as ThemeId) : 'dark'
    this.notificationsEnabled = s.notificationsEnabled
    this.startMinimized = s.startMinimized
    this.cacheMaxMB = s.cacheMaxMB || 250
    document.documentElement.dataset.theme = this.theme
  }

  async save(patch: Partial<main.AppSettings>): Promise<void> {
    this.saving = true
    try {
      const next = main.AppSettings.createFrom({
        theme: patch.theme ?? this.theme,
        notificationsEnabled: patch.notificationsEnabled ?? this.notificationsEnabled,
        startMinimized: patch.startMinimized ?? this.startMinimized,
        cacheMaxMB: patch.cacheMaxMB ?? this.cacheMaxMB,
      })
      const saved = await updateSettings(next)
      this.apply(saved)
      await this.refreshCacheStats()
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
    try {
      this.cacheStats = await clearMediaCache()
    } finally {
      this.clearing = false
    }
  }
}

export const settingsStore = new SettingsStore()
