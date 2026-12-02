<script lang="ts">
  import { sendTyping } from '../api/wa'
  import { chatsStore } from '../stores/chats.svelte'
  import { connection } from '../stores/connection.svelte'
  import { replyAuthorFallback, senderColor } from '../utils/format'

  let text = $state('')
  let textareaEl = $state<HTMLTextAreaElement | null>(null)
  let previewUrl = $state<string | null>(null)

  let lastTypingSentAt = 0
  let isComposing = false
  let stopTypingTimer: ReturnType<typeof setTimeout> | null = null
  let prevChatId: string | null = null

  let submitting = $state(false)
  let online = $derived(connection.status.state === 'online')
  let hasAttachment = $derived(chatsStore.pendingAttachment !== null)
  let canSend = $derived(
    online && !submitting &&
      !chatsStore.uploadingMedia &&
      chatsStore.activeChatId !== null &&
      (text.trim().length > 0 || hasAttachment),
  )

  function formatFileSize(bytes: number): string {
    if (bytes < 1024) return `${bytes} B`
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
  }

  function resizeTextarea(): void {
    const el = textareaEl
    if (!el) return
    el.style.height = 'auto'
    el.style.height = `${Math.min(el.scrollHeight, 140)}px`
  }

  function stopTyping(chatId: string | null): void {
    if (stopTypingTimer) {
      clearTimeout(stopTypingTimer)
      stopTypingTimer = null
    }
    if (isComposing && chatId) {
      isComposing = false
      lastTypingSentAt = 0
      void sendTyping(chatId, false)
    }
  }

  function notifyTyping(): void {
    const chatId = chatsStore.activeChatId
    if (!chatId || !online) return
    const now = Date.now()
    if (!isComposing || now - lastTypingSentAt > 4000) {
      isComposing = true
      lastTypingSentAt = now
      void sendTyping(chatId, true)
    }
    if (stopTypingTimer) clearTimeout(stopTypingTimer)
    stopTypingTimer = setTimeout(() => {
      stopTyping(chatId)
    }, 3000)
  }

  function handleInput(): void {
    resizeTextarea()
    if (text.trim().length > 0) {
      notifyTyping()
    } else {
      stopTyping(chatsStore.activeChatId)
    }
  }

  async function submit(): Promise<void> {
    if (!canSend) return
    const payload = text
    const chatId = chatsStore.activeChatId
    const hasFile = chatsStore.pendingAttachment !== null
    submitting = true
    stopTyping(chatId)
    try {
      const sent = hasFile
        ? await chatsStore.sendPendingAttachment(payload)
        : await chatsStore.sendText(payload)
      if (sent && chatsStore.activeChatId === chatId && text === payload) {
        text = ''
        queueMicrotask(resizeTextarea)
      }
    } finally {
      submitting = false
    }
  }

  function handlePaste(e: ClipboardEvent): void {
    const items = e.clipboardData?.items
    if (!items) return
    for (const item of items) {
      if (item.kind === 'file') {
        const file = item.getAsFile()
        if (file) {
          e.preventDefault()
          chatsStore.setPendingFile(file)
          return
        }
      }
    }
  }

  function handleKeydown(e: KeyboardEvent): void {
    if (e.key === 'Escape') {
      if (chatsStore.pendingAttachment) {
        e.preventDefault()
        chatsStore.clearPendingAttachment()
        return
      }
      if (chatsStore.replyTo) {
        e.preventDefault()
        chatsStore.setReplyTo(null)
        return
      }
    }
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault()
      void submit()
    }
  }

  // Create and revoke object URL for staged pasted image attachment
  $effect(() => {
    const att = chatsStore.pendingAttachment
    if (!att || att.kind !== 'file' || !att.file.type.startsWith('image/')) {
      previewUrl = null
      return
    }
    const url = URL.createObjectURL(att.file)
    previewUrl = url
    return () => {
      URL.revokeObjectURL(url)
    }
  })

  // Reset typing state on chat switch and focus input when reply is chosen
  $effect(() => {
    const current = chatsStore.activeChatId
    if (prevChatId && prevChatId !== current) {
      stopTyping(prevChatId)
    }
    prevChatId = current
    return () => {
      stopTyping(current)
    }
  })

  $effect(() => {
    if (chatsStore.replyTo) {
      queueMicrotask(() => textareaEl?.focus())
    }
  })
</script>

<div class="composer-wrap">
  {#if chatsStore.sendError}
    <div class="send-error">
      <span>{chatsStore.sendError}</span>
      <button type="button" onclick={() => (chatsStore.sendError = null)}>×</button>
    </div>
  {/if}

  {#if chatsStore.replyTo}
    {@const r = chatsStore.replyTo}
    {@const author = r.fromMe ? 'You' : r.senderName || replyAuthorFallback(r.senderJid)}
    <div class="reply-bar" style:border-left-color={senderColor(r.senderJid || r.id)}>
      <div class="reply-info">
        <span class="reply-author">{author}</span>
        <span class="reply-text">{r.body || `[${r.type}]`}</span>
      </div>
      <button
        type="button"
        class="reply-close"
        aria-label="Cancel reply"
        onclick={() => chatsStore.setReplyTo(null)}
      >
        ×
      </button>
    </div>
  {/if}

  {#if chatsStore.pendingAttachment}
    {@const att = chatsStore.pendingAttachment}
    <div class="attach-bar">
      {#if previewUrl}
        <img class="attach-thumb" src={previewUrl} alt="Attachment preview" />
      {:else}
        <span class="attach-icon">📄</span>
      {/if}
      <div class="reply-info">
        <span class="attach-name">{att.name}</span>
        <span class="reply-text">{formatFileSize(att.size)} · Press Enter to send</span>
      </div>
      <button
        type="button"
        class="reply-close"
        aria-label="Remove attachment"
        onclick={() => chatsStore.clearPendingAttachment()}
      >
        ×
      </button>
    </div>
  {/if}

  <div class="composer">
    <button
      type="button"
      class="attach-btn"
      title="Attach image or file"
      aria-label="Attach image or file"
      disabled={submitting || !online || chatsStore.uploadingMedia || chatsStore.activeChatId === null}
      onclick={async () => { if (await chatsStore.pickAttachment()) await submit() }}
    >
      📎
    </button>

    <textarea
      bind:this={textareaEl}
      bind:value={text}
      oninput={handleInput}
      onkeydown={handleKeydown}
      onpaste={handlePaste}
      rows="1"
      disabled={submitting || !online || chatsStore.uploadingMedia}
      placeholder={online
        ? hasAttachment
          ? 'Add a caption (optional)…'
          : 'Type a message, paste an image, or drop a file'
        : 'Waiting for connection…'}
    ></textarea>

    <button
      type="button"
      class="send-btn"
      disabled={!canSend}
      aria-label="Send message"
      onclick={() => void submit()}
    >
      {chatsStore.uploadingMedia ? 'Sending…' : 'Send'}
    </button>
  </div>
</div>

<style>
  .composer-wrap {
    flex-shrink: 0;
    background-color: var(--bg-panel);
    border-top: 1px solid var(--border-subtle);
    padding: 8px 14px 10px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .send-error {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 6px 10px;
    border-radius: var(--radius-sm);
    background-color: rgba(241, 92, 109, 0.14);
    color: var(--danger);
    font-size: 12px;
  }

  .reply-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 6px 10px;
    border-left: 3px solid var(--accent);
    border-radius: var(--radius-sm);
    background-color: var(--bg-elevated);
  }

  .reply-info {
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 1px;
  }

  .reply-author {
    font-size: 12px;
    font-weight: 600;
    color: var(--accent);
  }

  .reply-text {
    font-size: 12px;
    color: var(--text-secondary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .reply-close {
    width: 24px;
    height: 24px;
    border-radius: 50%;
    color: var(--text-secondary);
    font-size: 16px;
    line-height: 1;
    flex-shrink: 0;
  }

  .reply-close:hover {
    background-color: var(--bg-hover);
    color: var(--text-primary);
  }

  .composer {
    display: flex;
    align-items: flex-end;
    gap: 8px;
  }

  .attach-bar {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 6px 10px;
    border-radius: var(--radius-sm);
    background-color: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
  }

  .attach-thumb {
    width: 40px;
    height: 40px;
    border-radius: 4px;
    object-fit: cover;
    flex-shrink: 0;
  }

  .attach-icon {
    font-size: 20px;
    flex-shrink: 0;
  }

  .attach-name {
    font-size: 12.5px;
    font-weight: 600;
    color: var(--text-primary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .attach-bar .reply-info {
    flex: 1;
  }

  .attach-btn {
    width: 38px;
    height: 38px;
    border-radius: var(--radius-md);
    background-color: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
    color: var(--text-secondary);
    font-size: 16px;
    display: flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    transition: background-color 100ms ease, color 100ms ease;
  }

  .attach-btn:hover:not(:disabled) {
    background-color: var(--bg-hover);
    color: var(--text-primary);
  }

  .attach-btn:disabled {
    opacity: 0.4;
    cursor: default;
  }

  textarea {
    flex: 1;
    resize: none;
    min-height: 38px;
    max-height: 140px;
    padding: 9px 12px;
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-md);
    background-color: var(--bg-elevated);
    color: var(--text-primary);
    font: inherit;
    font-size: 14px;
    line-height: 1.4;
    outline: none;
    overflow-y: auto;
  }

  textarea:focus {
    border-color: var(--border-strong);
  }

  textarea::placeholder {
    color: var(--text-muted);
  }

  textarea:disabled {
    opacity: 0.6;
  }

  .send-btn {
    height: 38px;
    padding: 0 16px;
    border-radius: var(--radius-md);
    background-color: var(--accent);
    color: #111b21;
    font-weight: 600;
    font-size: 13.5px;
    flex-shrink: 0;
    transition: background-color 100ms ease, opacity 100ms ease;
  }

  .send-btn:hover:not(:disabled) {
    background-color: var(--accent-hover);
  }

  .send-btn:disabled {
    opacity: 0.4;
    cursor: default;
  }
</style>
