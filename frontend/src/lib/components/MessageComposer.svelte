<script lang="ts">
  import VoiceRecorder from './VoiceRecorder.svelte'
  import { tick } from 'svelte'
  import { listFavoriteStickers, sendTyping } from '../api/wa'
  import { chatsStore } from '../stores/chats.svelte'
  import { connection } from '../stores/connection.svelte'
  import { replyAuthorFallback, senderColor } from '../utils/format'
  import AttachmentProgress from './AttachmentProgress.svelte'
  import LinkPreviewCard from './LinkPreviewCard.svelte'

  let failedPreviews = $state<Record<string, boolean>>({})
  let previewAttempts = $state<Record<string, number>>({})
  let { voiceOpen = $bindable(false) }: { voiceOpen?: boolean } = $props()
  let microphoneButton = $state<HTMLButtonElement>()

  async function closeVoice() {
    voiceOpen = false
    await tick()
    microphoneButton?.focus()
  }

  let favorites = $state<Promise<string[]> | null>(null)
  let text = $state('')
  let textareaEl = $state<HTMLTextAreaElement | null>(null)
  let previewUrl = $state<string | null>(null)
  let composerLinkURL = $state<string | null>(null)
  let composerLinkDismissed = $state(false)
  let linkDetectTimer: ReturnType<typeof setTimeout> | null = null

  const COMPOSER_URL_RE = /\b(?:https?:\/\/|www\.)[^\s<>"'\)\]]+/i

  let lastTypingSentAt = 0
  let isComposing = false
  let stopTypingTimer: ReturnType<typeof setTimeout> | null = null
  let prevChatId: string | null = null
  const drafts = new Map<string, string>()

  let online = $derived(connection.status.state === 'online')
  let hasAttachment = $derived(chatsStore.pendingAttachment !== null)
  let canSend = $derived(
    online &&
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
      void sendTyping(chatId, false).catch(() => {})
    }
  }

  function notifyTyping(): void {
    const chatId = chatsStore.activeChatId
    if (!chatId || !online) return
    const now = Date.now()
    if (!isComposing || now - lastTypingSentAt > 4000) {
      isComposing = true
      lastTypingSentAt = now
      void sendTyping(chatId, true).catch(() => {})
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
    if (!canSend || voiceOpen) return
    const payload = text
    const chatId = chatsStore.activeChatId
    const hasFile = chatsStore.pendingAttachment !== null

    if (!hasFile) {
      const replyId = chatsStore.replyTo?.id ?? ''
      text = ''
      if (chatId) drafts.delete(chatId)
      if (chatsStore.replyTo) chatsStore.setReplyTo(null)
      composerLinkURL = null
      composerLinkDismissed = false
      stopTyping(chatId)
      queueMicrotask(() => {
        resizeTextarea()
        textareaEl?.focus()
      })
      void chatsStore.sendText(payload, replyId)
      return
    }

    if (chatsStore.sendPendingAttachment(payload)) {
      stopTyping(chatId)
      text = ''
      if (chatId) drafts.delete(chatId)
      await tick()
      resizeTextarea()
      textareaEl?.focus()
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

  let picker: HTMLInputElement
  let pickerChat: string | null
  let previewFailed = $state(false)

  function openPreview(node: HTMLDialogElement) {
    node.showModal()
    return { destroy() { node.close() } }
  }

  $effect(() => {
    const file = chatsStore.pendingAttachment
    previewFailed = false
    if (!file) { previewUrl = null; return }
    const url = URL.createObjectURL(file)
    previewUrl = url
    return () => URL.revokeObjectURL(url)
  })

  // Reset typing/voice/favorites and save/restore draft text on chat switch
  $effect(() => {
    const current = chatsStore.activeChatId
    untrack(() => {
      if (prevChatId && prevChatId !== current) {
        if (text.trim()) {
          drafts.set(prevChatId, text)
        } else {
          drafts.delete(prevChatId)
        }
        text = current ? (drafts.get(current) ?? '') : ''
        favorites = null
        voiceOpen = false
        stopTyping(prevChatId)
        queueMicrotask(resizeTextarea)
      }
      prevChatId = current
    })
    return () => {
      stopTyping(current)
    }
  })

  $effect(() => {
    const val = text
    if (linkDetectTimer) {
      clearTimeout(linkDetectTimer)
      linkDetectTimer = null
    }
    const match = val.match(COMPOSER_URL_RE)
    const found = match ? match[0].replace(/[.,;:!?]+$/, '') : null
    if (!found) {
      composerLinkURL = null
      composerLinkDismissed = false
      return
    }
    if (found !== untrack(() => composerLinkURL)) {
      composerLinkDismissed = false
    }
    linkDetectTimer = setTimeout(() => {
      linkDetectTimer = null
      composerLinkURL = found
    }, 250)
    return () => {
      if (linkDetectTimer) {
        clearTimeout(linkDetectTimer)
        linkDetectTimer = null
      }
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

  <input hidden type="file" bind:this={picker} onchange={() => {
    const file = picker.files?.[0]
    if (file && pickerChat === chatsStore.activeChatId) chatsStore.setPendingFile(file)
    picker.value = ''
  }} />

  {#if chatsStore.pendingAttachment}
    {@const file = chatsStore.pendingAttachment}
    <dialog class="attachment-preview" use:openPreview aria-label="Attachment preview"
      oncancel={(e) => { e.preventDefault(); chatsStore.clearPendingAttachment() }}>
      <h2>Review attachment</h2>
      {#if previewUrl && !previewFailed}
        {#if file.type.startsWith('image/')}
          <img src={previewUrl} alt={file.name} onerror={() => previewFailed = true} />
        {:else if file.type.startsWith('video/')}
          <!-- svelte-ignore a11y_media_has_caption -->
          <video src={previewUrl} controls preload="metadata" onerror={() => previewFailed = true}></video>
        {/if}
      {/if}
      {#if previewFailed}<p>Preview unavailable for this format.</p>{/if}
      <strong>{file.name}</strong>
      <small>{formatFileSize(file.size)}</small>
      <textarea aria-label="Attachment caption" placeholder="Add a caption" bind:value={text}></textarea>
      {#if chatsStore.preview}<AttachmentProgress transfer={chatsStore.preview} />{/if}
      <footer>
        <button onclick={() => chatsStore.clearPendingAttachment()}>Cancel</button>
        <button disabled={!canSend || voiceOpen || chatsStore.preview?.phase === 'failed'} onclick={submit}>Send</button>
      </footer>
    </dialog>
  {/if}

  {#if !voiceOpen && composerLinkURL && !composerLinkDismissed && !chatsStore.pendingAttachment}
    <div class="link-preview-bar">
      <div class="link-preview-inner">
        <LinkPreviewCard url={composerLinkURL} compact />
      </div>
      <button
        type="button"
        class="reply-close"
        aria-label="Dismiss link preview"
        onclick={() => (composerLinkDismissed = true)}
      >
        ×
      </button>
    </div>
  {/if}

  {#if favorites}
    <section class="favorites" aria-label="Favorite stickers">
      <strong>Favorite stickers</strong>
      <button type="button" onclick={() => { favorites = null; void chatsStore.sendSticker() }}>Choose WebP file…</button>
      <button type="button" aria-label="Close stickers" onclick={() => favorites = null}>×</button>
      <div class="sticker-grid">
        {#await favorites}
          <span>Loading favorites…</span>
        {:then ids}
          {#each ids as id}
            {#if failedPreviews[id]}
              <button type="button" onclick={() => {
                previewAttempts[id] = (previewAttempts[id] ?? 0) + 1
                failedPreviews[id] = false
              }}>Retry preview</button>
            {:else}
              <button type="button" aria-label="Send favorite sticker" onclick={() => { favorites = null; void chatsStore.sendSticker(id) }}>
                <img loading="lazy" src={'/media/favorite?id=' + encodeURIComponent(id) + '&attempt=' + (previewAttempts[id] ?? 0)}
                  alt="Sticker" onerror={() => failedPreviews[id] = true} />
              </button>
            {/if}
          {:else}
            <span>No favorite stickers synced.</span>
          {/each}
        {:catch}
          <button type="button" onclick={() => favorites = listFavoriteStickers()}>Couldn’t load favorites. Retry</button>
        {/await}
      </div>
    </section>
  {/if}
  {#if voiceOpen && chatsStore.activeChatId}
    {#key chatsStore.activeChatId}
      <VoiceRecorder chatId={chatsStore.activeChatId} {online} onClose={closeVoice} />
    {/key}
  {:else}
  <div class="composer">
    <button
      type="button"
      class="attach-btn"
      title="Attach image or file"
      aria-label="Attach image or file"
      disabled={!online || chatsStore.uploadingMedia || chatsStore.activeChatId === null}
      onclick={() => { pickerChat = chatsStore.activeChatId; picker.click() }}
    >
      📎
    </button>

    <button type="button" class="attach-btn" title="Send a sticker" aria-label="Send a sticker"
      disabled={!online || chatsStore.uploadingMedia || !chatsStore.activeChatId}
      aria-expanded={favorites !== null} onclick={() => favorites = favorites ? null : listFavoriteStickers()}>
      <svg width="21" height="21" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true">
        <path d="M14 21H6a3 3 0 0 1-3-3V6a3 3 0 0 1 3-3h12a3 3 0 0 1 3 3v8l-7 7Zm0 0v-4a3 3 0 0 1 3-3h4"/>
      </svg>
    </button>

    <textarea
      bind:this={textareaEl}
      bind:value={text}
      oninput={handleInput}
      onkeydown={handleKeydown}
      onpaste={handlePaste}
      rows="1"
      disabled={!online || chatsStore.uploadingMedia}
      placeholder={online
        ? hasAttachment
          ? 'Add a caption (optional)…'
          : 'Type a message, paste an image, or drop a file'
        : 'Waiting for connection…'}
    ></textarea>

    <button type="button" class="attach-btn" bind:this={microphoneButton}
      title="Record voice message" aria-label="Record voice message"
      disabled={chatsStore.uploadingMedia || !online || !chatsStore.activeChatId}
      onclick={() => { favorites = null; chatsStore.sendError = null; voiceOpen = true }}>
        <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true">
          <rect x="9" y="2" width="6" height="13" rx="3"/><path d="M5 10a7 7 0 0 0 14 0M12 17v5m-4 0h8"/>
        </svg>
    </button>
    <button
      type="button"
      class="send-btn"
      disabled={!canSend}
      aria-label="Send message"
      onclick={submit}
    >
      {chatsStore.uploadingMedia ? 'Sending…' : 'Send'}
    </button>
  </div>
  {/if}
</div>

<style>
  .favorites { padding: 10px; }
  .favorites strong { margin-right: 12px; }
  .favorites button { color: inherit; background: transparent; border: 0; cursor: pointer; }
  .sticker-grid { display: flex; flex-wrap: wrap; gap: 6px; max-height: 220px; overflow: auto; padding-top: 8px; }
  .sticker-grid img { width: 64px; height: 64px; object-fit: contain; }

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

  .attachment-preview {
    width: min(520px, 90vw);
    max-height: 85vh;
    box-sizing: border-box;
    padding: 22px;
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-md);
    background: var(--bg-elevated);
    color: var(--text-primary);
  }
  .attachment-preview[open] { display: grid; gap: 12px; }
  .attachment-preview::backdrop { background: rgb(0 0 0 / 65%); }
  .attachment-preview h2 { margin: 0; font-size: 18px; }
  .attachment-preview strong { overflow-wrap: anywhere; }
  .attachment-preview small { color: var(--text-secondary); }
  .attachment-preview img, .attachment-preview video {
    width: 100%; max-height: 45vh; object-fit: contain; background: #111;
  }
  .attachment-preview textarea { resize: vertical; padding: 8px; color: inherit; background: var(--bg-hover); }
  .attachment-preview footer { display: flex; gap: 8px; justify-content: flex-end; }
  .attachment-preview button { padding: 7px 16px; border-radius: var(--radius-sm); }
  .attachment-preview button:last-child { background: var(--accent); }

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

  .link-preview-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 12px;
    border-top: 1px solid var(--border-subtle);
    background-color: var(--bg-panel);
  }

  .link-preview-inner {
    flex: 1;
    min-width: 0;
  }
</style>
