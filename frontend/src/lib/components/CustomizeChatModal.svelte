<script lang="ts">
  import { untrack } from 'svelte'
  import { dialogFocus } from '../utils/dialog'
  import type { store } from '../../../wailsjs/go/models'
  import { chatsStore } from '../stores/chats.svelte'
  import { displayChatName } from '../utils/format'
  import Avatar from './Avatar.svelte'

  interface Props {
    chat: store.Chat | null
    onClose: () => void
  }

  let { chat, onClose }: Props = $props()

  let nameInput = $state('')
  let busy = $state(false)

  // Always reflect the latest chat object from chatsStore when open
  let liveChat = $derived(
    chat ? (chatsStore.chats.find((c) => c.id === chat.id) ?? chat) : null,
  )

  $effect(() => {
    const c = chat
    if (!c) return
    untrack(() => {
      nameInput = c.customName ?? ''
      busy = false
    })
  })

  async function saveName(): Promise<void> {
    if (!liveChat || busy) return
    busy = true
    try {
      await chatsStore.setCustomName(liveChat.id, nameInput.trim())
    } finally {
      busy = false
    }
  }

  async function resetName(): Promise<void> {
    if (!liveChat || busy) return
    busy = true
    try {
      nameInput = ''
      await chatsStore.setCustomName(liveChat.id, '')
    } finally {
      busy = false
    }
  }

  async function chooseAvatar(): Promise<void> {
    if (!liveChat || busy) return
    busy = true
    try {
      await chatsStore.pickCustomAvatar(liveChat.id)
    } finally {
      busy = false
    }
  }

  async function resetAvatar(): Promise<void> {
    if (!liveChat || busy) return
    busy = true
    try {
      await chatsStore.clearCustomAvatar(liveChat.id)
    } finally {
      busy = false
    }
  }
</script>

<svelte:window
  onkeydown={(e) => {
    if (liveChat && e.key === 'Escape') {
      e.preventDefault()
      onClose()
    }
  }}
/>

{#if liveChat}
  {@const label = displayChatName(liveChat.name, liveChat.id)}
  <div class="backdrop" role="presentation" onclick={onClose}>
    <div
      class="modal" use:dialogFocus
      role="dialog"
      aria-modal="true"
      aria-label="Customize appearance"
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={(e) => {
        if (e.key === 'Escape') {
          e.preventDefault()
          onClose()
        }
      }}
    >
      <header class="modal-head">
        <h3>Customize appearance</h3>
        <button type="button" class="close-btn" aria-label="Close" onclick={onClose}>✕</button>
      </header>

      <div class="modal-body">
        <p class="hint">
          Changes here only appear locally in <strong>wa-desktop</strong> and are never sent to WhatsApp.
        </p>

        <div class="avatar-section">
          <Avatar jid={liveChat.id} {label} size={68} />
          <div class="avatar-actions">
            <button type="button" class="btn primary" disabled={busy} onclick={chooseAvatar}>
              Choose local avatar…
            </button>
            {#if liveChat.hasCustomAvatar}
              <button type="button" class="btn ghost" disabled={busy} onclick={resetAvatar}>
                Reset avatar
              </button>
            {/if}
          </div>
        </div>

        <form
          class="name-form"
          onsubmit={(e) => {
            e.preventDefault()
            void saveName()
          }}
        >
          <label class="field-label" for="custom-name-input">Local display name</label>
          <input
            id="custom-name-input"
            type="text"
            class="text-input"
            placeholder={label}
            bind:value={nameInput}
            disabled={busy}
            maxlength="80"
          />
          <div class="form-actions">
            {#if liveChat.customName}
              <button type="button" class="btn ghost" disabled={busy} onclick={resetName}>
                Reset name
              </button>
            {/if}
            <div class="spacer"></div>
            <button type="button" class="btn ghost" onclick={onClose}>Done</button>
            <button type="submit" class="btn primary" disabled={busy}>Save name</button>
          </div>
        </form>
      </div>
    </div>
  </div>
{/if}

<style>
  .backdrop {
    position: fixed;
    inset: var(--titlebar-height) 0 0;
    background-color: rgba(0, 0, 0, 0.58);
    display: flex;
    align-items: center;
    justify-content: center;
    z-index: 110;
  }

  .modal {
    width: 100%;
    max-width: 400px;
    background-color: var(--bg-panel);
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-md);
    box-shadow: 0 18px 40px rgba(0, 0, 0, 0.5);
    overflow: hidden;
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
    font-size: 14.5px;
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
    padding: 16px;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }

  .hint {
    margin: 0;
    font-size: 12px;
    color: var(--text-secondary);
    line-height: 1.4;
  }

  .avatar-section {
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 10px 12px;
    border-radius: var(--radius-sm);
    background-color: var(--bg-elevated);
  }

  .avatar-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }

  .name-form {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .field-label {
    font-size: 12px;
    font-weight: 600;
    color: var(--text-secondary);
  }

  .text-input {
    width: 100%;
    padding: 8px 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-strong);
    background-color: var(--bg-app);
    color: var(--text-primary);
    font: inherit;
    font-size: 13.5px;
    outline: none;
  }

  .text-input:focus {
    border-color: var(--accent);
  }

  .form-actions {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 4px;
  }

  .spacer {
    flex: 1;
  }

  .btn {
    padding: 6px 12px;
    border-radius: var(--radius-sm);
    font-size: 12.5px;
    font-weight: 600;
    transition: background-color 100ms ease, opacity 100ms ease;
  }

  .btn:disabled {
    opacity: 0.5;
  }

  .btn.primary {
    background-color: var(--accent);
    color: var(--on-accent);
  }

  .btn.primary:hover:not(:disabled) {
    filter: brightness(1.06);
  }

  .btn.ghost {
    color: var(--text-secondary);
    background-color: transparent;
  }

  .btn.ghost:hover:not(:disabled) {
    background-color: var(--bg-hover);
    color: var(--text-primary);
  }
</style>
