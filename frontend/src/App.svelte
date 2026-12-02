<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import ChatList from './lib/components/ChatList.svelte'
  import LoginView from './lib/components/LoginView.svelte'
  import MessageView from './lib/components/MessageView.svelte'
  import QuickSwitcher from './lib/components/QuickSwitcher.svelte'
  import TitleBar from './lib/components/TitleBar.svelte'
  import { setWindowFocus } from './lib/api/window'
  import { chatsStore } from './lib/stores/chats.svelte'
  import { connection } from './lib/stores/connection.svelte'

  let quickSwitchOpen = $state(false)

  // Mount-only initialization: onMount never tracks reactive $state reads inside init/hydrate/reloadChats.
  onMount(() => {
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
        chatsStore.reset()
      })
    }
  })

  function handleWindowKeydown(e: KeyboardEvent): void {
    if (connection.status.state === 'logged_out') return

    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault()
      quickSwitchOpen = !quickSwitchOpen
      return
    }

    if (quickSwitchOpen) return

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
  <TitleBar />

  {#if connection.status.state === 'logged_out'}
    <main class="login-shell">
      <LoginView />
    </main>
  {:else}
    <main class="workspace">
      <ChatList onOpenQuickSwitch={() => (quickSwitchOpen = true)} />
      <MessageView />
    </main>
    <QuickSwitcher open={quickSwitchOpen} onClose={() => (quickSwitchOpen = false)} />
  {/if}
</div>

<style>
  .app-root {
    display: flex;
    flex-direction: column;
    width: 100%;
    height: 100%;
    background-color: var(--bg-app);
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
