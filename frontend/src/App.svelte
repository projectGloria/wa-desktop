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

  let quickSwitchOpen = $state(false)
  let searchOpen = $state(false)
  let settingsOpen = $state(false)

  // Mount-only initialization: onMount never tracks reactive $state reads inside init/hydrate/reloadChats.
  onMount(() => {
    void settingsStore.init()
    void setWindowFocus(document.hasFocus()).catch(() => {})
    const offConn = connection.init()
    const offChats = chatsStore.init()
    return () => {
      offChats()
      offConn()
    }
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
    if (connection.status.state === 'logged_out') return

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
    if (tag === 'INPUT' || tag === 'TEXTAREA') return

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
  <TitleBar onOpenSettings={() => (settingsOpen = true)} />

  {#if connection.status.state === 'logged_out'}
    <main class="login-shell">
      <LoginView />
    </main>
  {:else}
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
    z-index: 80;
    pointer-events: none;
  }

  .toast.error {
    border-color: var(--danger);
    color: var(--danger);
  }

  .login-shell {
    flex: 1;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 24px;
  }

  .workspace {
    flex: 1;
    min-height: 0;
    display: flex;
    overflow: hidden;
  }
</style>
