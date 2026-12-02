<script lang="ts">
  import { untrack } from 'svelte'
  import { chatsStore } from '../stores/chats.svelte'
  import { connection } from '../stores/connection.svelte'
  import { displayChatName, formatChatTimestamp } from '../utils/format'
  import Avatar from './Avatar.svelte'

  interface Props {
    onOpenQuickSwitch: () => void
  }

  let { onOpenQuickSwitch }: Props = $props()

  const ROW_HEIGHT = 68
  const OVERSCAN = 6

  let scroller = $state<HTMLDivElement | null>(null)
  let scrollTop = $state(0)
  let viewportHeight = $state(600)
  let confirmLogout = $state(false)

  let totalHeight = $derived(chatsStore.chats.length * ROW_HEIGHT)
  let startIndex = $derived(Math.max(0, Math.floor(scrollTop / ROW_HEIGHT) - OVERSCAN))
  let endIndex = $derived(
    Math.min(
      chatsStore.chats.length,
      Math.ceil((scrollTop + viewportHeight) / ROW_HEIGHT) + OVERSCAN,
    ),
  )
  let visibleChats = $derived(chatsStore.chats.slice(startIndex, endIndex))

  let scrollRafPending = false

  function handleScroll(): void {
    if (!scroller || scrollRafPending) return
    scrollRafPending = true
    requestAnimationFrame(() => {
      scrollRafPending = false
      if (!scroller) return
      scrollTop = scroller.scrollTop
      const remaining = scroller.scrollHeight - (scroller.scrollTop + scroller.clientHeight)
      if (remaining < 320 && chatsStore.hasMoreChats && !chatsStore.loadingChats) {
        void chatsStore.loadMoreChats()
      }
    })
  }

  $effect(() => {
    const el = scroller
    if (!el) return
    viewportHeight = el.clientHeight || 600
    const ro = new ResizeObserver(() => {
      viewportHeight = el.clientHeight || 600
    })
    ro.observe(el)
    return () => ro.disconnect()
  })

  // Keep active chat scrolled into view only when activeChatId itself changes
  $effect(() => {
    const id = chatsStore.activeChatId
    const el = scroller
    if (!id || !el) return
    const list = untrack(() => chatsStore.chats)
    const idx = list.findIndex((c) => c.id === id)
    if (idx === -1) return
    const rowTop = idx * ROW_HEIGHT
    const rowBottom = rowTop + ROW_HEIGHT
    if (rowTop < el.scrollTop) {
      el.scrollTop = rowTop
    } else if (rowBottom > el.scrollTop + el.clientHeight) {
      el.scrollTop = rowBottom - el.clientHeight
    }
  })

  async function handleLogout(): Promise<void> {
    confirmLogout = false
    chatsStore.reset()
    await connection.logout()
  }
</script>

<aside class="sidebar">
  <div class="sidebar-top">
    <button
      type="button"
      class="search-trigger"
      onclick={onOpenQuickSwitch}
      title="Quick switch chat (Ctrl+K)"
    >
      <span class="search-label">Jump to chat…</span>
      <kbd>Ctrl+K</kbd>
    </button>
  </div>

  {#if connection.status.state === 'offline'}
    <div class="offline-bar">
      <span>Offline</span>
      <button
        type="button"
        class="link-btn"
        disabled={connection.busy}
        onclick={() => connection.reconnect()}
      >
        Reconnect
      </button>
    </div>
  {/if}

  <div
    class="chat-scroller"
    bind:this={scroller}
    onscroll={handleScroll}
    role="listbox"
    aria-label="Chats"
  >
    {#if chatsStore.chats.length === 0}
      <div class="empty-list">
        {#if chatsStore.loadingChats || connection.status.state === 'connecting'}
          <p>Loading chats…</p>
        {:else}
          <p>No chats cached yet.</p>
          <p class="empty-sub">History sync will populate chats automatically.</p>
        {/if}
      </div>
    {:else}
      <div class="virtual-spacer" style:height="{totalHeight}px">
        {#each visibleChats as chat, i (chat.id)}
          {@const index = startIndex + i}
          {@const label = displayChatName(chat.name, chat.id)}
          {@const active = chat.id === chatsStore.activeChatId}
          <button
            type="button"
            role="option"
            aria-selected={active}
            class="chat-row"
            class:active
            style:transform="translateY({index * ROW_HEIGHT}px)"
            style:height="{ROW_HEIGHT}px"
            onclick={() => chatsStore.selectChat(chat.id)}
          >
            <Avatar jid={chat.id} {label} size={42} />

            <div class="chat-body">
              <div class="chat-top-line">
                <span class="chat-name">{label}</span>
                <span class="chat-time" class:has-unread={chat.unreadCount > 0}>
                  {formatChatTimestamp(chat.lastMessageTs)}
                </span>
              </div>

              <div class="chat-bottom-line">
                <span class="chat-preview">
                  {chat.lastMessagePreview || 'No messages yet'}
                </span>
                <span class="chat-badges">
                  {#if chat.pinned > 0}
                    <span class="pin-dot" title="Pinned">•</span>
                  {/if}
                  {#if chat.unreadCount > 0}
                    <span class="unread-badge">
                      {chat.unreadCount > 99 ? '99+' : chat.unreadCount}
                    </span>
                  {/if}
                </span>
              </div>
            </div>
          </button>
        {/each}
      </div>
    {/if}
  </div>

  <div class="sidebar-footer">
    {#if confirmLogout}
      <span class="footer-label">Unlink device?</span>
      <div class="footer-actions">
        <button type="button" class="danger-link" disabled={connection.busy} onclick={handleLogout}>
          Confirm
        </button>
        <button type="button" class="muted-link" onclick={() => (confirmLogout = false)}>
          Cancel
        </button>
      </div>
    {:else}
      <span class="footer-label">
        {connection.stats.chats} chats · {connection.stats.messages} msgs
      </span>
      <button
        type="button"
        class="muted-link"
        disabled={connection.busy}
        onclick={() => (confirmLogout = true)}
      >
        Log out
      </button>
    {/if}
  </div>
</aside>

<style>
  .sidebar {
    width: 310px;
    min-width: 260px;
    max-width: 360px;
    height: 100%;
    display: flex;
    flex-direction: column;
    background-color: var(--bg-panel);
    border-right: 1px solid var(--border-subtle);
    flex-shrink: 0;
  }

  .sidebar-top {
    padding: 10px 12px;
    border-bottom: 1px solid var(--border-subtle);
  }

  .search-trigger {
    width: 100%;
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 7px 10px;
    border-radius: var(--radius-md);
    background-color: var(--bg-elevated);
    color: var(--text-secondary);
    font-size: 13px;
    transition: background-color 100ms ease;
  }

  .search-trigger:hover {
    background-color: var(--bg-hover);
    color: var(--text-primary);
  }

  .search-trigger kbd {
    font-family: var(--font-mono);
    font-size: 11px;
    padding: 1px 5px;
    border-radius: var(--radius-sm);
    background-color: var(--bg-panel);
    border: 1px solid var(--border-strong);
    color: var(--text-muted);
  }

  .offline-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 6px 12px;
    background-color: rgba(241, 92, 109, 0.14);
    border-bottom: 1px solid rgba(241, 92, 109, 0.25);
    color: var(--danger);
    font-size: 12px;
  }

  .link-btn {
    color: var(--text-primary);
    font-weight: 600;
    font-size: 12px;
  }

  .chat-scroller {
    flex: 1;
    overflow-y: auto;
    overflow-x: hidden;
    position: relative;
  }

  .virtual-spacer {
    position: relative;
    width: 100%;
  }

  .chat-row {
    position: absolute;
    top: 0;
    left: 0;
    width: 100%;
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 0 12px;
    text-align: left;
    border-bottom: 1px solid rgba(34, 45, 52, 0.55);
    transition: background-color 80ms ease;
  }

  .chat-row:hover {
    background-color: var(--bg-elevated);
  }

  .chat-row.active {
    background-color: var(--bg-active);
  }

  .chat-body {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 3px;
  }

  .chat-top-line,
  .chat-bottom-line {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .chat-name {
    font-size: 14px;
    font-weight: 500;
    color: var(--text-primary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .chat-time {
    font-size: 11px;
    color: var(--text-muted);
    flex-shrink: 0;
  }

  .chat-time.has-unread {
    color: var(--accent);
    font-weight: 600;
  }

  .chat-preview {
    font-size: 12.5px;
    color: var(--text-secondary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .chat-badges {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-shrink: 0;
  }

  .pin-dot {
    color: var(--text-muted);
    font-size: 14px;
    line-height: 1;
  }

  .unread-badge {
    min-width: 18px;
    height: 18px;
    padding: 0 5px;
    border-radius: 999px;
    background-color: var(--accent);
    color: #111b21;
    font-size: 11px;
    font-weight: 700;
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }

  .empty-list {
    padding: 32px 16px;
    text-align: center;
    color: var(--text-secondary);
    font-size: 13px;
  }

  .empty-list p {
    margin: 0 0 6px;
  }

  .empty-sub {
    font-size: 12px;
    color: var(--text-muted);
  }

  .sidebar-footer {
    height: 36px;
    padding: 0 12px;
    border-top: 1px solid var(--border-subtle);
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 11.5px;
    color: var(--text-muted);
    flex-shrink: 0;
  }

  .footer-actions {
    display: flex;
    gap: 10px;
  }

  .muted-link {
    color: var(--text-secondary);
    font-size: 11.5px;
  }

  .muted-link:hover {
    color: var(--text-primary);
  }

  .danger-link {
    color: var(--danger);
    font-size: 11.5px;
    font-weight: 600;
  }
</style>
