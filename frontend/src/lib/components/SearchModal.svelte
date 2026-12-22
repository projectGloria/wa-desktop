<script lang="ts">
  import { tick, untrack } from 'svelte'
  import { dialogFocus } from '../utils/dialog'
  import type { store } from '../../../wailsjs/go/models'
  import { searchMessages } from '../api/wa'
  import { chatsStore } from '../stores/chats.svelte'
  import { formatChatTimestamp } from '../utils/format'

  interface Props {
    open: boolean
    onClose: () => void
  }

  let { open, onClose }: Props = $props()

  let query = $state('')
  let scopeCurrentChat = $state(false)
  let results = $state<store.SearchHit[]>([])
  let loading = $state(false)
  let selectedIdx = $state(0)
  let inputEl = $state<HTMLInputElement | null>(null)
  let debounceTimer: ReturnType<typeof setTimeout> | null = null
  let searchSeq = 0

  $effect(() => {
    if (open) {
      untrack(() => {
        query = ''
        results = []
        selectedIdx = 0
        scopeCurrentChat = false
        void tick().then(() => inputEl?.focus())
      })
    } else if (debounceTimer) {
      clearTimeout(debounceTimer)
      debounceTimer = null
    }
    return () => {
      if (debounceTimer) {
        clearTimeout(debounceTimer)
        debounceTimer = null
      }
    }
  })

  function runSearch(): void {
    if (debounceTimer) clearTimeout(debounceTimer)
    const trimmed = query.trim()
    if (!trimmed) {
      searchSeq++
      results = []
      loading = false
      return
    }
    loading = true
    const seq = ++searchSeq
    const chatScope = scopeCurrentChat && chatsStore.activeChatId ? chatsStore.activeChatId : ''
    debounceTimer = setTimeout(async () => {
      try {
        const hits = await searchMessages(trimmed, chatScope, 40)
        if (seq !== searchSeq) return
        results = hits ?? []
        selectedIdx = 0
      } catch {
        if (seq === searchSeq) results = []
      } finally {
        if (seq === searchSeq) loading = false
      }
    }, 120)
  }

  function pick(hit: store.SearchHit): void {
    void chatsStore.jumpToMessage(hit.chatId, hit.messageId)
    searchSeq++
    onClose()
  }

  function handleKeydown(e: KeyboardEvent): void {
    if (e.isComposing) return
    if (!open) return
    if (e.key === 'Escape') {
      e.preventDefault()
      searchSeq++
      onClose()
    } else if (e.key === 'ArrowDown' && results.length > 0) {
      e.preventDefault()
      selectedIdx = (selectedIdx + 1) % results.length
    } else if (e.key === 'ArrowUp' && results.length > 0) {
      e.preventDefault()
      selectedIdx = (selectedIdx - 1 + results.length) % results.length
    } else if (e.key === 'Enter' && results[selectedIdx]) {
      e.preventDefault()
      pick(results[selectedIdx])
    }
  }
</script>

<svelte:window
  onkeydown={(e) => {
    if (!e.defaultPrevented && open && e.key === 'Escape') {
      e.preventDefault()
      searchSeq++
      onClose()
    }
  }}
/>

{#if open}
  <div
    class="backdrop"
    role="presentation"
    onclick={(e) => {
      if (e.target === e.currentTarget) {
        searchSeq++
        onClose()
      }
    }}
  >
    <div
      class="modal" use:dialogFocus
      role="dialog"
      aria-modal="true"
      aria-label="Search messages"
      tabindex="-1"
      onkeydown={handleKeydown}
    >
      <div class="search-head">
        <input
          bind:this={inputEl}
          type="text"
          class="search-input"
          placeholder="Search messages…"
          bind:value={query}
          oninput={runSearch}
        />
        {#if chatsStore.activeChatId}
          <label class="scope-toggle">
            <input
              type="checkbox"
              bind:checked={scopeCurrentChat}
              onchange={runSearch}
            />
            <span>Current chat</span>
          </label>
        {/if}
      </div>

      <div class="results">
        {#if loading}
          <div class="empty">Searching…</div>
        {:else if !query.trim()}
          <div class="empty">Type keywords to search local message history</div>
        {:else if results.length === 0}
          <div class="empty">No matching messages found</div>
        {:else}
          {#each results as hit, idx (hit.chatId + ':' + hit.messageId)}
            <button
              type="button"
              class="hit-row"
              class:selected={idx === selectedIdx}
              onclick={() => pick(hit)}
              onmouseenter={() => (selectedIdx = idx)}
            >
              <div class="hit-top">
                <span class="hit-chat">{hit.chatName}</span>
                <span class="hit-time">{formatChatTimestamp(hit.timestamp)}</span>
              </div>
              <div class="hit-body">
                {#if hit.fromMe}
                  <span class="hit-sender">You:</span>
                {:else if hit.senderName}
                  <span class="hit-sender">{hit.senderName}:</span>
                {/if}
                <span>{hit.body}</span>
              </div>
            </button>
          {/each}
        {/if}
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
    align-items: flex-start;
    justify-content: center;
    padding-top: 36px;
    z-index: 55;
  }

  .modal {
    width: min(560px, calc(100vw - 32px));
    max-height: min(520px, calc(100vh - 120px));
    display: flex;
    flex-direction: column;
    background: var(--bg-panel);
    border: 1px solid var(--border-strong);
    border-radius: 10px;
    box-shadow: 0 18px 48px rgba(0, 0, 0, 0.45);
    overflow: hidden;
  }

  .search-head {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 12px 14px;
    border-bottom: 1px solid var(--border-subtle);
  }

  .search-input {
    flex: 1;
    min-width: 0;
    background: transparent;
    border: none;
    outline: none;
    color: var(--text-primary);
    font: inherit;
    font-size: 14px;
  }

  .scope-toggle {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 12px;
    color: var(--text-secondary);
    flex-shrink: 0;
    cursor: pointer;
  }

  .results {
    flex: 1;
    overflow-y: auto;
    padding: 6px;
  }

  .empty {
    padding: 28px 16px;
    text-align: center;
    font-size: 13px;
    color: var(--text-muted);
  }

  .hit-row {
    width: 100%;
    text-align: left;
    padding: 9px 12px;
    border-radius: 6px;
    display: flex;
    flex-direction: column;
    gap: 3px;
  }

  .hit-row.selected,
  .hit-row:hover {
    --text-muted: var(--text-secondary);
    background: var(--bg-hover);
  }

  .hit-top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .hit-chat {
    font-size: 13px;
    font-weight: 600;
    color: var(--text-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .hit-time {
    font-size: 11px;
    color: var(--text-muted);
    flex-shrink: 0;
  }

  .hit-body {
    font-size: 12px;
    color: var(--text-secondary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .hit-sender {
    font-weight: 600;
    color: var(--text-primary);
    margin-right: 4px;
  }
</style>
