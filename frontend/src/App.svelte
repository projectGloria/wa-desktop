<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import ChatList from './lib/components/ChatList.svelte'
  import LoginView from './lib/components/LoginView.svelte'
  import MessageView from './lib/components/MessageView.svelte'
  import QuickSwitcher from './lib/components/QuickSwitcher.svelte'
  import SearchModal from './lib/components/SearchModal.svelte'
  import SettingsModal from './lib/components/SettingsModal.svelte'
  import TitleBar from './lib/components/TitleBar.svelte'
  import { setWindowFocus } from './lib/api/window'
  import { chatsStore } from './lib/stores/chats.svelte'
  import { connection } from './lib/stores/connection.svelte'
  import { settingsStore } from './lib/stores/settings.svelte'

  let busy = $derived(connection.status.state === 'connecting' || Boolean(connection.status.syncing))
  // Once shown, the workspace stays mounted through reconnects so drafts and recordings survive.
  let workspaceReady = $state(false)
  let loadingMessages = $derived(busy && !workspaceReady)
  let quickSwitchOpen = $state(false)
  let searchOpen = $state(false)
  let settingsOpen = $state(false)

  // Mount-only initialization: onMount never tracks reactive $state reads inside init/hydrate/reloadChats.
  onMount(() => {
    const offSettings = settingsStore.init()
    void setWindowFocus(document.hasFocus()).catch(() => {})
    const offConn = connection.init()
    const offChats = chatsStore.init()
    return () => {
      offChats()
      offConn()
      offSettings()
    }
  })

  $effect(() => {
    if (connection.status.state === 'logged_out') workspaceReady = false
    else if (!busy) workspaceReady = true
  })

  $effect(() => {
    if (connection.status.state === 'logged_out') {
      untrack(() => {
        quickSwitchOpen = false
        searchOpen = false
        chatsStore.reset()
      })
    }
  })

  function handleWindowKeydown(e: KeyboardEvent): void {
    if (loadingMessages || connection.status.state === 'logged_out') return

    if ((e.ctrlKey || e.metaKey) && e.shiftKey && e.key.toLowerCase() === 'f') {
      e.preventDefault()
      quickSwitchOpen = false
      settingsOpen = false
      searchOpen = !searchOpen
      return
    }

    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault()
      searchOpen = false
      settingsOpen = false
      quickSwitchOpen = !quickSwitchOpen
      return
    }

    if (quickSwitchOpen || searchOpen || settingsOpen) return

    const tag = (e.target as HTMLElement | null)?.tagName
    if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return
    if (document.querySelector('[role="dialog"], [role="menu"], dialog[open], .voice-recorder')) return

    if (e.key === 'ArrowDown') {
      e.preventDefault()
      chatsStore.selectAdjacentChat(1)
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      chatsStore.selectAdjacentChat(-1)
    }
  }
</script>

<svelte:window
  onkeydown={handleWindowKeydown}
  onfocus={() => {
    void setWindowFocus(true).catch(() => {})
    void chatsStore.markActiveChatRead()
  }}
  onblur={() => void setWindowFocus(false).catch(() => {})}
  ondragover={(e) => e.preventDefault()}
  ondrop={(e) => e.preventDefault()}
/>

<div class="app-root">
  <TitleBar
    onOpenSettings={() => {
      quickSwitchOpen = false
      searchOpen = false
      settingsOpen = true
    }}
  />

  {#if connection.status.state === 'logged_out'}
    <main class="login-shell">
      <LoginView />
    </main>
  {:else if loadingMessages}
    <main class="sync-screen" role="status" aria-live="polite">
      <div class="sync-bubble" aria-hidden="true"><i></i><i></i><i></i></div>
      <h1>{connection.status.state === 'connecting' ? 'Connecting to WhatsApp' : 'Syncing your messages'}</h1>
    </main>
  {:else}
    {#if busy}
      <div class="sync-strip" role="status">
        {connection.status.state === 'connecting' ? 'Reconnecting to WhatsApp…' : 'Syncing your messages…'}
      </div>
    {/if}
    {#if connection.status.syncError}
      <div class="sync-error" role="alert">{connection.status.syncError}</div>
    {/if}
    <main class="workspace">
      <ChatList
        onOpenQuickSwitch={() => (quickSwitchOpen = true)}
        onOpenSearch={() => (searchOpen = true)}
      />
      <MessageView onOpenSearch={() => (searchOpen = true)} />
    </main>
    <QuickSwitcher open={quickSwitchOpen} onClose={() => (quickSwitchOpen = false)} />
    <SearchModal open={searchOpen} onClose={() => (searchOpen = false)} />
  {/if}

  <SettingsModal open={settingsOpen} onClose={() => (settingsOpen = false)} />

  {#if chatsStore.toast}
    <div class="toast" class:error={chatsStore.toast.isError} role="status">
      {chatsStore.toast.text}
    </div>
  {/if}
</div>

<style>
  .app-root {
    position: relative;
    display: flex;
    flex-direction: column;
    width: 100%;
    height: 100%;
    background-color: var(--bg-app);
  }

  .toast {
    position: fixed;
    left: 50%;
    bottom: 22px;
    transform: translateX(-50%);
    padding: 8px 16px;
    border-radius: 999px;
    background: var(--bg-panel);
    border: 1px solid var(--border-strong);
    color: var(--text-primary);
    font-size: 12.5px;
    font-weight: 500;
    box-shadow: 0 8px 24px rgba(0, 0, 0, 0.35);
    z-index: 200;
    pointer-events: none;
  }

  .toast.error {
    border-color: var(--danger);
    color: var(--danger);
  }

  .login-shell {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    display: flex;
    padding: 24px;
  }

  .sync-screen {
    flex: 1;
    display: grid;
    place-content: center;
    justify-items: center;
    gap: 18px;
  }

  .sync-screen h1 { font-size: 18px; font-weight: 500; }
  .sync-strip { padding: 4px 16px; font-size: 12px; text-align: center; color: var(--text-secondary); background: var(--bg-panel); }
  .sync-error { padding: 8px 16px; color: var(--text-primary); background: var(--bg-panel); }

  .sync-bubble {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 5px;
    width: 64px;
    height: 44px;
    border-radius: 18px 18px 18px 4px;
    background: var(--accent);
  }

  .sync-bubble i {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--bg-app);
    animation: sync-pulse 1.2s ease-in-out infinite;
  }
  .sync-bubble i:nth-child(2) { animation-delay: 140ms; }
  .sync-bubble i:nth-child(3) { animation-delay: 280ms; }
  @keyframes sync-pulse {
    0%, 60%, 100% { transform: translateY(0); }
    30% { transform: translateY(-5px); }
  }
  @media (prefers-reduced-motion: reduce) {
    .sync-bubble i { animation: none; }
  }

  .workspace {
    flex: 1;
    min-height: 0;
    display: flex;
    overflow: hidden;
  }
</style>
