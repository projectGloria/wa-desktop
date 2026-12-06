<script lang="ts">
  import { onMount } from 'svelte'
  import {
    closeWindow,
    isWindowMaximised,
    minimiseWindow,
    saveWindowGeometry,
    toggleMaximiseWindow,
  } from '../api/window'
  import { connection } from '../stores/connection.svelte'

  interface Props {
    onOpenSettings?: () => void
  }

  let { onOpenSettings }: Props = $props()

  let maximised = $state(false)

  const statusLabels: Record<string, string> = {
    connecting: 'Connecting',
    online: 'Online',
    offline: 'Offline',
    logged_out: 'Logged out',
  }

  async function syncMaximisedState(): Promise<void> {
    try {
      maximised = await isWindowMaximised()
    } catch {
      // Ignore outside Wails runtime
    }
  }

  function handleToggleMaximise(): void {
    toggleMaximiseWindow()
    setTimeout(() => void syncMaximisedState(), 50)
  }

  onMount(() => {
    void syncMaximisedState()
    let resizeTimer: ReturnType<typeof setTimeout> | null = null
    const onResize = () => {
      if (resizeTimer) clearTimeout(resizeTimer)
      resizeTimer = setTimeout(() => {
        resizeTimer = null
        void syncMaximisedState()
        void saveWindowGeometry().catch(() => {})
      }, 250)
    }
    window.addEventListener('resize', onResize)
    return () => {
      if (resizeTimer) clearTimeout(resizeTimer)
      window.removeEventListener('resize', onResize)
    }
  })
</script>

<header class="titlebar">
  <div class="titlebar-drag" role="presentation" ondblclick={handleToggleMaximise}>
    <span class="brand-dot" aria-hidden="true"></span>
    <span class="brand-name">wa-desktop</span>

    <span
      class="status-pill"
      data-state={connection.status.state}
      title={connection.status.error || statusLabels[connection.status.state]}
    >
      <span class="status-dot" aria-hidden="true"></span>
      <span>{statusLabels[connection.status.state] ?? 'Offline'}</span>
    </span>
  </div>

  <div class="titlebar-controls">
    {#if onOpenSettings}
      <button
        type="button"
        class="control-btn"
        aria-label="Settings"
        title="Settings"
        onclick={onOpenSettings}
      >
        ⚙
      </button>
    {/if}

    <button
      type="button"
      class="control-btn"
      aria-label="Minimize"
      onclick={minimiseWindow}
    >
      <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
        <rect x="0" y="4.5" width="10" height="1" fill="currentColor" />
      </svg>
    </button>

    <button
      type="button"
      class="control-btn"
      aria-label={maximised ? 'Restore' : 'Maximize'}
      onclick={handleToggleMaximise}
    >
      {#if maximised}
        <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
          <path
            d="M2.5 0.5h7v7h-2v2h-7v-7h2v-2zm1 1v1h4v4h1v-5h-5zm-2 2v5h5v-5h-5z"
            fill="currentColor"
          />
        </svg>
      {:else}
        <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
          <rect
            x="0.5"
            y="0.5"
            width="9"
            height="9"
            fill="none"
            stroke="currentColor"
            stroke-width="1"
          />
        </svg>
      {/if}
    </button>

    <button
      type="button"
      class="control-btn close-btn"
      aria-label="Hide to tray"
      title="Hide to tray"
      onclick={closeWindow}
    >
      <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
        <path
          d="M1 1l8 8M9 1l-8 8"
          stroke="currentColor"
          stroke-width="1.2"
          stroke-linecap="square"
        />
      </svg>
    </button>
  </div>
</header>

<style>
  .titlebar {
    height: var(--titlebar-height);
    display: flex;
    align-items: center;
    justify-content: space-between;
    background-color: var(--bg-panel);
    border-bottom: 1px solid var(--border-subtle);
    --wails-draggable: drag;
    flex-shrink: 0;
  }

  .titlebar-drag {
    flex: 1;
    height: 100%;
    display: flex;
    align-items: center;
    gap: 8px;
    padding-left: 12px;
    font-size: 12px;
    font-weight: 600;
    color: var(--text-secondary);
    letter-spacing: 0.02em;
  }

  .brand-dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background-color: var(--accent);
  }

  .status-pill {
    margin-left: 8px;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 2px 8px;
    border-radius: 999px;
    background-color: var(--bg-elevated);
    font-size: 11px;
    font-weight: 500;
    color: var(--text-secondary);
  }

  .status-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background-color: var(--text-muted);
  }

  .status-pill[data-state='online'] .status-dot {
    background-color: var(--accent);
  }

  .status-pill[data-state='connecting'] .status-dot {
    background-color: #f5b841;
  }

  .status-pill[data-state='offline'] .status-dot {
    background-color: var(--danger);
  }

  .titlebar-controls {
    display: flex;
    height: 100%;
    --wails-draggable: no-drag;
  }

  .control-btn {
    width: 46px;
    height: 100%;
    display: flex;
    align-items: center;
    justify-content: center;
    color: var(--text-secondary);
    transition: background-color 100ms ease, color 100ms ease;
  }

  .control-btn:hover {
    background-color: var(--bg-hover);
    color: var(--text-primary);
  }

  .close-btn:hover {
    background-color: var(--danger-bg);
    color: #ffffff;
  }
</style>
