<script lang="ts">
  import { untrack } from 'svelte'
  import { dialogFocus } from '../utils/dialog'
  import { settingsStore, type ThemeId } from '../stores/settings.svelte'
  import { formatFileSize } from '../utils/format'

  interface Props {
    open: boolean
    onClose: () => void
  }

  let { open, onClose }: Props = $props()

  const CACHE_OPTIONS = [100, 250, 500, 1000]
  const THEME_OPTIONS: { id: ThemeId; label: string; bg: string; accent: string }[] = [
    { id: 'dark', label: 'Dark', bg: '#111b21', accent: '#00a884' },
    { id: 'light', label: 'Light', bg: '#efeae2', accent: '#008069' },
    { id: 'claude-light', label: 'Claude Light', bg: '#faf9f5', accent: '#d97757' },
    { id: 'claude-dark', label: 'Claude Dark', bg: '#141413', accent: '#d97757' },
  ]

  $effect(() => {
    if (open) {
      untrack(() => {
        settingsStore.error = null
        void settingsStore.refreshCacheStats()
      })
    }
  })

  function handleKeydown(e: KeyboardEvent): void {
    if (!e.defaultPrevented && open && e.key === 'Escape') {
      e.preventDefault()
      onClose()
    }
  }
</script>

<svelte:window onkeydown={handleKeydown} />

{#if open}
  <div
    class="backdrop"
    role="presentation"
    onclick={(e) => {
      if (e.target === e.currentTarget) onClose()
    }}
  >
    <div class="modal" use:dialogFocus role="dialog" aria-modal="true" aria-label="Settings">
      <div class="modal-head">
        <h2>Settings</h2>
        <button type="button" class="close-btn" aria-label="Close settings" onclick={onClose}>✕</button>
      </div>

      <div class="modal-body">
        {#if settingsStore.error}
          <p class="setting-error" role="alert">{settingsStore.error}</p>
        {/if}
        <div class="setting-row theme-row">
          <div class="setting-info">
            <div class="setting-title">Theme</div>
            <div class="setting-desc">Choose your preferred color palette</div>
          </div>
          <div class="theme-grid">
            {#each THEME_OPTIONS as t (t.id)}
              <button
                type="button"
                class="theme-card"
                class:active={settingsStore.theme === t.id}
                disabled={settingsStore.saving}
                onclick={() => void settingsStore.save({ theme: t.id })}
              >
                <span class="swatch" style:background={t.bg}>
                  <span class="swatch-dot" style:background={t.accent}></span>
                </span>
                <span>{t.label}</span>
              </button>
            {/each}
          </div>
        </div>

        <div class="setting-row">
          <div class="setting-info">
            <div class="setting-title">Desktop notifications</div>
            <div class="setting-desc">Show native Windows alerts for incoming messages</div>
          </div>
          <label class="toggle">
            <input
              type="checkbox"
              checked={settingsStore.notificationsEnabled}
              disabled={settingsStore.saving}
              onchange={(e) =>
                void settingsStore.save({
                  notificationsEnabled: (e.currentTarget as HTMLInputElement).checked,
                })}
            />
            <span class="slider"></span>
          </label>
        </div>

        <div class="setting-row">
          <div class="setting-info">
            <div class="setting-title">Start minimized to tray</div>
            <div class="setting-desc">Launch hidden in the system tray on startup</div>
          </div>
          <label class="toggle">
            <input
              type="checkbox"
              checked={settingsStore.startMinimized}
              disabled={settingsStore.saving}
              onchange={(e) =>
                void settingsStore.save({
                  startMinimized: (e.currentTarget as HTMLInputElement).checked,
                })}
            />
            <span class="slider"></span>
          </label>
        </div>

        <div class="setting-row">
          <div class="setting-info">
            <div class="setting-title">Show link previews</div>
            <div class="setting-desc">Linked sites can see your IP address when a message with their link appears. Turn off to load previews one by one.</div>
          </div>
          <label class="toggle">
            <input
              type="checkbox"
              checked={settingsStore.linkPreviews}
              disabled={settingsStore.saving}
              onchange={(e) =>
                void settingsStore.save({
                  linkPreviews: (e.currentTarget as HTMLInputElement).checked,
                })}
            />
            <span class="slider"></span>
          </label>
        </div>

        <div class="setting-row">
          <div class="setting-info">
            <div class="setting-title">Media cache limit</div>
            <div class="setting-desc">
              Currently using {formatFileSize(settingsStore.cacheStats.usedBytes)} across
              {settingsStore.cacheStats.fileCount} cached files
            </div>
          </div>
          <select
            class="select-input"
            value={settingsStore.cacheMaxMB}
            disabled={settingsStore.saving}
            onchange={(e) =>
              void settingsStore.save({
                cacheMaxMB: Number((e.currentTarget as HTMLSelectElement).value),
              })}
          >
            {#each CACHE_OPTIONS as mb (mb)}
              <option value={mb}>{mb} MB</option>
            {/each}
          </select>
        </div>

        <div class="setting-row">
          <div class="setting-info">
            <div class="setting-title">Clear media cache</div>
            <div class="setting-desc">Remove downloaded images, videos, audio, and avatars from disk</div>
          </div>
          <button
            type="button"
            class="danger-btn"
            disabled={settingsStore.clearing}
            onclick={() => void settingsStore.clearCache()}
          >
            {settingsStore.clearing ? 'Clearing…' : 'Clear cache'}
          </button>
        </div>
      </div>
    </div>
  </div>
{/if}

<style>
  .backdrop {
    position: fixed;
    inset: var(--titlebar-height) 0 0;
    background: rgba(0, 0, 0, 0.55);
    display: flex;
    align-items: center;
    justify-content: center;
    z-index: 120;
  }

  .setting-error {
    color: var(--danger);
    font-size: 12px;
    margin: 0 0 10px;
  }

  .modal {
    width: min(480px, calc(100vw - 32px));
    max-height: calc(100% - 32px);
    display: flex;
    flex-direction: column;
    background: var(--bg-panel);
    border: 1px solid var(--border-strong);
    border-radius: 10px;
    box-shadow: 0 18px 48px rgba(0, 0, 0, 0.45);
    overflow: hidden;
  }

  .modal-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 14px 18px;
    border-bottom: 1px solid var(--border-subtle);
  }

  .modal-head h2 {
    margin: 0;
    font-size: 15px;
    font-weight: 600;
    color: var(--text-primary);
  }

  .close-btn {
    width: 28px;
    height: 28px;
    border-radius: 6px;
    color: var(--text-secondary);
    display: flex;
    align-items: center;
    justify-content: center;
  }

  .close-btn:hover {
    background: var(--bg-hover);
    color: var(--text-primary);
  }

  .modal-body {
    padding: 8px 18px 16px;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }

  .setting-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    padding-top: 10px;
    border-top: 1px solid var(--border-subtle);
  }

  .setting-row:first-child {
    border-top: none;
    padding-top: 6px;
  }

  .setting-info {
    min-width: 0;
  }

  .setting-title {
    font-size: 13px;
    font-weight: 600;
    color: var(--text-primary);
  }

  .setting-desc {
    font-size: 12px;
    color: var(--text-secondary);
    margin-top: 2px;
  }

  .theme-row {
    flex-direction: column;
    align-items: stretch;
    gap: 10px;
  }

  .theme-grid {
    display: grid;
    grid-template-columns: repeat(2, 1fr);
    gap: 8px;
  }

  .theme-card {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 7px 10px;
    border-radius: 7px;
    background: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
    font-size: 12.5px;
    color: var(--text-primary);
    transition: border-color 120ms ease, background-color 120ms ease;
  }

  .theme-card:hover {
    background: var(--bg-hover);
  }

  .theme-card.active {
    border-color: var(--accent);
    box-shadow: 0 0 0 1px var(--accent);
    font-weight: 600;
  }

  .swatch {
    width: 22px;
    height: 22px;
    border-radius: 50%;
    border: 1px solid var(--border-strong);
    display: flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  .swatch-dot {
    width: 9px;
    height: 9px;
    border-radius: 50%;
  }

  .select-input {
    background: var(--bg-elevated);
    color: var(--text-primary);
    border: 1px solid var(--border-strong);
    border-radius: 6px;
    padding: 5px 10px;
    font: inherit;
    font-size: 12px;
    flex-shrink: 0;
  }

  .toggle {
    position: relative;
    display: inline-block;
    width: 38px;
    height: 22px;
    flex-shrink: 0;
    cursor: pointer;
  }

  .toggle input {
    opacity: 0;
    width: 0;
    height: 0;
  }

  .slider {
    position: absolute;
    inset: 0;
    background: var(--border-strong);
    border-radius: 999px;
    transition: background 140ms ease;
  }

  .toggle input:focus-visible + .slider {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
  }

  .slider::before {
    content: '';
    position: absolute;
    width: 16px;
    height: 16px;
    left: 3px;
    top: 3px;
    border-radius: 50%;
    background: #ffffff;
    transition: transform 140ms ease;
  }

  .toggle input:checked + .slider {
    background: var(--accent);
  }

  .toggle input:checked + .slider::before {
    transform: translateX(16px);
  }

  .danger-btn {
    padding: 6px 12px;
    border-radius: 6px;
    font-size: 12px;
    font-weight: 600;
    background: rgba(241, 92, 109, 0.14);
    color: var(--danger);
    border: 1px solid rgba(241, 92, 109, 0.35);
    flex-shrink: 0;
  }

  .danger-btn:hover:not(:disabled) {
    background: var(--danger-bg);
    color: #ffffff;
  }

  .danger-btn:disabled {
    opacity: 0.6;
    cursor: default;
  }
</style>
