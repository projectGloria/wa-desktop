<script lang="ts">
  import { untrack } from 'svelte'
  import { dialogFocus } from '../utils/dialog'
  import type { store } from '../../../wailsjs/go/models'
  import { searchChats } from '../api/wa'
  import { chatsStore } from '../stores/chats.svelte'
  import {
    displayChatName,
    formatChatTimestamp,
  } from '../utils/format'
  import Avatar from './Avatar.svelte'

  interface Props {
    open: boolean
    onClose: () => void
  }

  let { open, onClose }: Props = $props()

  let query = $state('')
  let results = $state<store.Chat[]>([])
  let selectedIndex = $state(0)
  let inputEl = $state<HTMLInputElement | null>(null)
  let searchTimer: ReturnType<typeof setTimeout> | null = null
  let searchSeq = 0

  $effect(() => {
    if (!open) {
      if (searchTimer) {
        clearTimeout(searchTimer)
        searchTimer = null
      }
      return
    }
    untrack(() => {
      query = ''
      selectedIndex = 0
      void runSearch('')
      queueMicrotask(() => inputEl?.focus())
    })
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
      const list = await searchChats(q.trim(), 30)
      if (seq !== searchSeq) return
      results = list ?? []
      selectedIndex = 0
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
    }, 80)
  }

  function pick(chat: store.Chat): void {
    void chatsStore.selectChat(chat.id)
    onClose()
  }

  function handleKeydown(e: KeyboardEvent): void {
    if (e.isComposing) return
    if (e.key === 'Escape') {
      e.preventDefault()
      onClose()
      return
    }
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      if (results.length > 0) {
        selectedIndex = (selectedIndex + 1) % results.length
      }
      return
    }
    if (e.key === 'ArrowUp') {
      e.preventDefault()
      if (results.length > 0) {
        selectedIndex = (selectedIndex - 1 + results.length) % results.length
      }
      return
    }
    if (e.key === 'Enter' && results[selectedIndex]) {
      e.preventDefault()
      pick(results[selectedIndex])
    }
  }
</script>

{#if open}
  <div class="backdrop" role="presentation" onclick={onClose}>
    <div
      class="modal" use:dialogFocus
      role="dialog"
      aria-modal="true"
      aria-label="Quick switch chat"
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={handleKeydown}
    >
      <input
        bind:this={inputEl}
        bind:value={query}
        oninput={handleInput}
        type="text"
        class="search-input"
        placeholder="Search chats by name or number…"
      />

      <div class="results">
        {#if results.length === 0}
          <p class="empty">No matching chats</p>
        {:else}
          {#each results as chat, i (chat.id)}
            {@const label = displayChatName(chat.name, chat.id)}
            <button
              type="button"
              class="result-row"
              class:selected={i === selectedIndex}
              onmouseenter={() => (selectedIndex = i)}
              onclick={() => pick(chat)}
            >
              <Avatar jid={chat.id} {label} size={32} />
              <span class="meta">
                <span class="name-line">
                  <span class="name">{label}</span>
                  {#if chat.hidden}
                    <span class="hidden-pill">Hidden</span>
                  {/if}
                </span>
                {#if chat.lastMessagePreview}
                  <span class="preview">{chat.lastMessagePreview}</span>
                {/if}
              </span>
              <span class="time">{formatChatTimestamp(chat.lastMessageTs)}</span>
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
    background-color: rgba(0, 0, 0, 0.55);
    display: flex;
    align-items: flex-start;
    justify-content: center;
    padding: 48px 16px 16px;
    z-index: 100;
  }

  .modal {
    width: 100%;
    max-width: 480px;
    background-color: var(--bg-panel);
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-md);
    box-shadow: 0 18px 40px rgba(0, 0, 0, 0.45);
    overflow: hidden;
    display: flex;
    flex-direction: column;
  }

  .search-input {
    width: 100%;
    padding: 13px 16px;
    border: none;
    border-bottom: 1px solid var(--border-subtle);
    background-color: transparent;
    color: var(--text-primary);
    font: inherit;
    font-size: 14px;
    outline: none;
  }

  .search-input::placeholder {
    color: var(--text-muted);
  }

  .results {
    max-height: min(360px, calc(100vh - 160px));
    overflow-y: auto;
    padding: 6px;
  }

  .result-row {
    width: 100%;
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 10px;
    border-radius: var(--radius-sm);
    text-align: left;
  }

  .result-row.selected {
    --text-muted: var(--text-secondary);
    background-color: var(--bg-hover);
  }

  .meta {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }

  .name-line {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }

  .name {
    font-size: 13.5px;
    font-weight: 500;
    color: var(--text-primary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .hidden-pill {
    font-size: 10px;
    font-weight: 600;
    padding: 1px 5px;
    border-radius: 4px;
    background: var(--bg-elevated);
    border: 1px solid var(--border-strong);
    color: var(--text-muted);
    flex-shrink: 0;
  }

  .preview {
    font-size: 12px;
    color: var(--text-secondary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .time {
    font-size: 11px;
    color: var(--text-muted);
    flex-shrink: 0;
  }

  .empty {
    margin: 0;
    padding: 20px;
    text-align: center;
    color: var(--text-muted);
    font-size: 13px;
  }
</style>
