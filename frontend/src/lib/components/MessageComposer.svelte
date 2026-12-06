<script lang="ts">
  import Recorder from 'opus-recorder'
  import encoderPath from 'opus-recorder/dist/encoderWorker.min.js?url'
  import { onDestroy, tick } from 'svelte'
  import { listFavoriteStickers, sendTyping, uploadMediaFile } from '../api/wa'
  import { chatsStore } from '../stores/chats.svelte'
  import { connection } from '../stores/connection.svelte'
  import { replyAuthorFallback, senderColor } from '../utils/format'
  import LinkPreviewCard from './LinkPreviewCard.svelte'

  let failedPreviews = $state<Record<string, boolean>>({})
  let previewAttempts = $state<Record<string, number>>({})
  let voiceState = $state<'idle' | 'starting' | 'recording' | 'finishing' | 'ready'>('idle')
  let recorder: Recorder | null = null
  let voiceFile: File | null = null
  let recordingChat: string | null = null
  let voiceSeconds = $state(0)
  let voiceTimer: ReturnType<typeof setInterval> | undefined
  let finishTimer: ReturnType<typeof setTimeout> | undefined

  function discardVoice() {
    const previous = recorder
    const opening = voiceState === 'starting'
    recorder = null
    clearInterval(voiceTimer)
    clearTimeout(finishTimer)
    voiceFile = null
    recordingChat = null
    voiceState = 'idle'
    if (!opening) previous?.close()
  }

  onDestroy(discardVoice)

  async function startVoice() {
    if (voiceState !== 'idle') return
    recordingChat = chatsStore.activeChatId
    voiceState = 'starting'
    voiceSeconds = 0
    chatsStore.sendError = null
    let current: Recorder | null = null
    try {
      current = new Recorder({ encoderPath, encoderApplication: 2048, encoderBitRate: 24000 })
      recorder = current
      current.ondataavailable = bytes => {
        if (!current || current !== recorder) return
        clearTimeout(finishTimer)
        voiceFile = new File([bytes], 'voice.ogg', { type: 'audio/ogg' })
        voiceState = 'ready'
        recorder = null
        current.close()
        void sendVoice()
      }
      await current.start()
      if (current !== recorder) { current.close(); return }
      voiceState = 'recording'
      const started = Date.now()
      voiceTimer = setInterval(() => voiceSeconds = Math.floor((Date.now() - started) / 1000), 250)
    } catch (err) {
      current?.close()
      if (current !== recorder) return
      chatsStore.sendError = 'Could not start microphone: ' + String(err)
      discardVoice()
    }
  }

  async function sendVoice() {
    if (voiceState === 'recording') {
      voiceState = 'finishing'
      clearInterval(voiceTimer)
      clearTimeout(finishTimer)
      finishTimer = setTimeout(() => {
        if (voiceState === 'finishing') {
          chatsStore.sendError = 'Voice recording produced no audio data.'
          discardVoice()
        }
      }, 2000)
      recorder?.stop()
      return
    }
    const chatId = recordingChat
    if (!voiceFile || !chatId || chatId !== chatsStore.activeChatId || submitting) return
    const reply = chatsStore.replyTo
    submitting = true
    chatsStore.sendError = null
    try {
      await uploadMediaFile(chatId, voiceFile, '', reply?.id ?? '', 'voice')
      if (chatId === chatsStore.activeChatId && chatsStore.replyTo === reply) chatsStore.setReplyTo(null)
      discardVoice()
    } catch (err) {
      if (chatId === chatsStore.activeChatId) chatsStore.sendError = String(err)
    } finally {
      submitting = false
      await tick()
      if (chatId === chatsStore.activeChatId) textareaEl?.focus()
    }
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
    if (!canSend || voiceState !== 'idle') return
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

    submitting = true
    stopTyping(chatId)
    try {
      const sent = await chatsStore.sendPendingAttachment(payload)
      if (sent && chatsStore.activeChatId === chatId && text === payload) {
        text = ''
        if (chatId) drafts.delete(chatId)
        queueMicrotask(resizeTextarea)
      }
    } finally {
      submitting = false
      await tick()
      if (chatsStore.activeChatId === chatId && document.activeElement === document.body) {
        textareaEl?.focus()
      }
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

  // Reset typing/voice/favorites and save/restore draft text on chat switch
  $effect(() => {
    const current = chatsStore.activeChatId
    if (prevChatId && prevChatId !== current) {
      if (text.trim()) {
        drafts.set(prevChatId, text)
      } else {
        drafts.delete(prevChatId)
      }
      text = current ? (drafts.get(current) ?? '') : ''
      favorites = null
      discardVoice()
      stopTyping(prevChatId)
      queueMicrotask(resizeTextarea)
    }
    prevChatId = current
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
    if (found !== composerLinkURL) {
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

  {#if composerLinkURL && !composerLinkDismissed && !chatsStore.pendingAttachment}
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
  <div class="composer">
    <button
      type="button"
      class="attach-btn"
      title="Attach image or file"
      aria-label="Attach image or file"
      disabled={voiceState !== 'idle' || submitting || !online || chatsStore.uploadingMedia || chatsStore.activeChatId === null}
      onclick={async () => { if (await chatsStore.pickAttachment()) await submit() }}
    >
      📎
    </button>

    <button type="button" class="attach-btn" title="Send a sticker" aria-label="Send a sticker"
      disabled={voiceState !== 'idle' || submitting || !online || chatsStore.uploadingMedia || !chatsStore.activeChatId}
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

    {#if voiceState !== 'idle'}
      <span>{voiceState === 'starting' ? 'Opening mic…' : voiceState === 'ready' ? 'Voice message ready' : 'Recording'} {Math.floor(voiceSeconds / 60)}:{String(voiceSeconds % 60).padStart(2, '0')}</span>
    {/if}
    <button type="button" class="attach-btn"
      title={voiceState === 'idle' ? 'Record voice message' : 'Discard recording'}
      aria-label={voiceState === 'idle' ? 'Record voice message' : 'Discard recording'}
      disabled={submitting || chatsStore.uploadingMedia || (voiceState === 'idle' && (!online || !chatsStore.activeChatId))}
      onclick={() => voiceState === 'idle' ? void startVoice() : discardVoice()}>
      {#if voiceState === 'idle'}
        <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true">
          <rect x="9" y="2" width="6" height="13" rx="3"/><path d="M5 10a7 7 0 0 0 14 0M12 17v5m-4 0h8"/>
        </svg>
      {:else}×{/if}
    </button>
    <button
      type="button"
      class="send-btn"
      disabled={voiceState === 'idle' ? !canSend : submitting || !online || !['recording','ready'].includes(voiceState)}
      aria-label="Send message"
      onclick={() => voiceState === 'idle' ? void submit() : void sendVoice()}
    >
      {chatsStore.uploadingMedia ? 'Sending…' : 'Send'}
    </button>
  </div>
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
