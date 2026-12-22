<script lang="ts">
  import { tick, untrack } from 'svelte'
  import { dialogFocus } from '../utils/dialog'
  import type { store } from '../../../wailsjs/go/models'
  import { searchChats } from '../api/wa'
  import { chatsStore } from '../stores/chats.svelte'
  import { displayChatName } from '../utils/format'
  import Avatar from './Avatar.svelte'

  interface Props {
    message: store.Message | null
    onClose: () => void
  }

  let { message, onClose }: Props = $props()

  let query = $state('')
  let results = $state<store.Chat[]>([])
  let selectedIds = $state<string[]>([])
  let sending = $state(false)
  let inputEl = $state<HTMLInputElement | null>(null)
  let searchTimer: ReturnType<typeof setTimeout> | null = null
  let searchSeq = 0

  $effect(() => {
    if (message) {
      untrack(() => {
        query = ''
        selectedIds = []
        sending = false
        void runSearch('')
        void tick().then(() => inputEl?.focus())
      })
    } else if (searchTimer) {
      clearTimeout(searchTimer)
      searchTimer = null
    }
    return () => {
      if (searchTimer) {
        clearTimeout(searchTimer)
        searchTimer = null
      }
    }
  })

  async function runSearch(q: string): Promise<void> {
    const seq = ++searchSeq
    try {
      const list = await searchChats(q.trim(), 40)
      if (seq !== searchSeq) return
      results = list ?? []
    } catch {
      if (seq === searchSeq) results = []
    }
  }

  function handleInput(): void {
    if (searchTimer) clearTimeout(searchTimer)
    const current = query
    searchTimer = setTimeout(() => {
      searchTimer = null
      void runSearch(current)
    }, 100)
  }

  function toggleChat(id: string): void {
    if (selectedIds.includes(id)) {
      selectedIds = selectedIds.filter((x) => x !== id)
    } else {
      selectedIds = [...selectedIds, id]
    }
  }

  async function submitForward(): Promise<void> {
    if (!message || selectedIds.length === 0 || sending) return
    sending = true
    try {
      const failed = await chatsStore.forwardMessage(message.chatId, message.id, selectedIds)
      if (failed.length === 0) onClose()
      else selectedIds = failed
    } finally {
      sending = false
    }
  }
</script>

<svelte:window
  onkeydown={(e) => {
    if (message && e.key === 'Escape') {
      e.preventDefault()
      onClose()
    }
  }}
/>

{#if message}
  <div
    class="backdrop"
    role="presentation"
    onclick={(e) => {
      if (e.target === e.currentTarget) onClose()
    }}
  >
    <div class="modal" use:dialogFocus role="dialog" aria-modal="true" aria-label="Forward message to">
      <div class="modal-head">
        <h3>Forward message to</h3>
        <button type="button" class="close-btn" aria-label="Close" onclick={onClose}>✕</button>
      </div>

      <div class="search-wrap">
        <input
          bind:this={inputEl}
          type="text"
          class="search-input"
          placeholder="Search contacts or groups…"
          bind:value={query}
          oninput={handleInput}
        />
      </div>

      <div class="chat-list">
        {#each results as chat (chat.id)}
          {@const checked = selectedIds.includes(chat.id)}
          <button
            type="button"
            class="chat-row"
            class:selected={checked}
            onclick={() => toggleChat(chat.id)}
          >
            <span class="checkbox" class:checked>{checked ? '✓' : ''}</span>
            <Avatar jid={chat.id} label={displayChatName(chat.name, chat.id)} size={36} />
            <div class="chat-meta">
              <div class="chat-name">{displayChatName(chat.name, chat.id)}</div>
              {#if chat.isGroup}
                <div class="chat-sub">Group</div>
              {/if}
            </div>
          </button>
        {:else}
          <div class="empty">No matching chats</div>
        {/each}
      </div>

      <div class="modal-foot">
        <span class="sel-count">
          {selectedIds.length === 0 ? 'Select chats' : `${selectedIds.length} selected`}
        </span>
        <button
          type="button"
          class="fwd-btn"
          disabled={selectedIds.length === 0 || sending}
          onclick={() => void submitForward()}
        >
          {sending ? 'Forwarding…' : 'Forward ↪'}
        </button>
      </div>
    </div>
  </div>
{/if}

<style>
  .backdrop {
    position: fixed;
    inset: var(--titlebar-height) 0 0;
    z-index: 65;
    background-color: rgba(0, 0, 0, 0.58);
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 20px;
  }

  .modal {
    width: 100%;
    max-width: 420px;
    max-height: 76vh;
    background-color: var(--bg-panel);
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-md);
    display: flex;
    flex-direction: column;
    overflow: hidden;
    box-shadow: 0 18px 44px rgba(0, 0, 0, 0.45);
  }

  .modal-head {
    padding: 12px 16px;
    border-bottom: 1px solid var(--border-subtle);
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .modal-head h3 {
    margin: 0;
    font-size: 15px;
    font-weight: 600;
    color: var(--text-primary);
  }

  .close-btn {
    width: 28px;
    height: 28px;
    border-radius: 50%;
    color: var(--text-secondary);
    display: flex;
    align-items: center;
    justify-content: center;
  }

  .close-btn:hover {
    background-color: var(--bg-hover);
    color: var(--text-primary);
  }

  .search-wrap {
    padding: 10px 14px;
    border-bottom: 1px solid var(--border-subtle);
  }

  .search-input {
    width: 100%;
    padding: 8px 12px;
    border-radius: var(--radius-sm);
    background-color: var(--bg-elevated);
    color: var(--text-primary);
    border: 1px solid var(--border-subtle);
    font-size: 13.5px;
    outline: none;
  }

  .search-input:focus {
    border-color: var(--accent);
  }

  .chat-list {
    flex: 1;
    overflow-y: auto;
    padding: 6px 8px;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  .chat-row {
    width: 100%;
    padding: 8px 10px;
    border-radius: var(--radius-sm);
    display: flex;
    align-items: center;
    gap: 10px;
    text-align: left;
  }

  .chat-row:hover {
    background-color: var(--bg-hover);
  }

  .chat-row.selected {
    background-color: color-mix(in srgb, var(--accent) 12%, transparent);
  }

  .checkbox {
    width: 18px;
    height: 18px;
    border-radius: 4px;
    border: 1.5px solid var(--border-strong);
    display: flex;
    align-items: center;
    justify-content: center;
    font-size: 12px;
    font-weight: 700;
    color: var(--on-accent);
    flex-shrink: 0;
  }

  .checkbox.checked {
    background-color: var(--accent);
    border-color: var(--accent);
  }

  .chat-meta {
    flex: 1;
    min-width: 0;
  }

  .chat-name {
    font-size: 14px;
    color: var(--text-primary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .chat-sub {
    font-size: 11.5px;
    color: var(--text-muted);
  }

  .empty {
    padding: 24px;
    text-align: center;
    font-size: 13px;
    color: var(--text-muted);
  }

  .modal-foot {
    padding: 10px 14px;
    border-top: 1px solid var(--border-subtle);
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .sel-count {
    font-size: 12.5px;
    color: var(--text-secondary);
  }

  .fwd-btn {
    padding: 8px 16px;
    border-radius: var(--radius-sm);
    background-color: var(--accent);
    color: var(--on-accent);
    font-weight: 600;
    font-size: 13px;
  }

  .fwd-btn:disabled {
    opacity: 0.5;
    cursor: default;
  }
</style>
