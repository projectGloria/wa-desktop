<script lang="ts">
  import VoiceRecorder from './VoiceRecorder.svelte'
  import { tick, untrack } from 'svelte'
  import { deleteOwnSticker, getGroupInfo, listFavoriteStickers, listOwnStickers, listRecentStickers, sendTyping, syncFavoriteStickers, type OutgoingVideoMeta } from '../api/wa'
  import type { store, wa } from '../../../wailsjs/go/models'
  import { chatsStore } from '../stores/chats.svelte'
  import { connection } from '../stores/connection.svelte'
  import { replyAuthorFallback, senderColor } from '../utils/format'
  import Avatar from './Avatar.svelte'
  import Icon from './Icon.svelte'
  import StickerMaker from './StickerMaker.svelte'
  import VideoEditor from './VideoEditor.svelte'
  import EmojiPicker from './EmojiPicker.svelte'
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
  let recentStickers = $state<string[]>([])
  let ownStickers = $state<string[]>([])
  let syncingStickers = $state(false)
  let stickerToDelete = $state<string | null>(null)
  let makerOpen = $state(false)
  let emojiOpen = $state(false)

  async function loadOwnStickers(): Promise<void> {
    try {
      ownStickers = await listOwnStickers()
    } catch (err) {
      chatsStore.sendError = String(err)
    }
  }

  async function loadRecentStickers(): Promise<void> {
    try {
      recentStickers = await listRecentStickers()
    } catch {
      recentStickers = []
    }
  }

  function toggleStickers(): void {
    emojiOpen = false
    stickerToDelete = null
    favorites = favorites ? null : listFavoriteStickers()
    if (favorites) {
      void loadOwnStickers()
      void loadRecentStickers()
    }
  }

  async function syncStickers(): Promise<void> {
    if (syncingStickers) return
    syncingStickers = true
    failedPreviews = {}
    try {
      const ids = await syncFavoriteStickers()
      favorites = Promise.resolve(ids)
      await Promise.all([loadOwnStickers(), loadRecentStickers()])
    } catch (err) {
      chatsStore.sendError = String(err)
    } finally {
      syncingStickers = false
    }
  }

  function sendSticker(id: string, source: 'favorite' | 'own' | 'recent'): void {
    favorites = null
    void chatsStore.sendSticker(id, source)
  }

  async function removeOwnSticker(id: string): Promise<void> {
    stickerToDelete = null
    try {
      await deleteOwnSticker(id)
    } catch (err) {
      chatsStore.sendError = String(err)
    }
    await loadOwnStickers()
  }

  function stickerSaved(id: string, send: boolean): void {
    makerOpen = false
    if (send) sendSticker(id, 'own')
    else void loadOwnStickers()
  }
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

  const groupParticipantsCache = new Map<string, wa.GroupParticipantInfo[]>()
  const draftMentions = new Map<string, Map<string, string>>()
  let mentionParticipants = $state<wa.GroupParticipantInfo[]>([])
  let mentionQuery = $state<string | null>(null)
  let mentionRange = $state<{ start: number; end: number } | null>(null)
  let mentionIndex = $state(0)
  let pendingMentions = new Map<string, string>()
  let loadingMentionsChat: string | null = null

  let filteredMentions = $derived.by(() => {
    if (mentionQuery === null) return []
    const q = mentionQuery.toLowerCase()
    if (!q) return mentionParticipants
    return mentionParticipants.filter(
      (p) =>
        p.name.toLowerCase().includes(q) ||
        (p.phone ?? '').toLowerCase().includes(q) ||
        p.jid.split('@')[0].includes(q),
    )
  })

  async function loadGroupParticipants(chatId: string): Promise<void> {
    if (!chatId || !chatsStore.activeChat?.isGroup) return
    const cached = groupParticipantsCache.get(chatId)
    if (cached) {
      if (chatsStore.activeChatId === chatId) mentionParticipants = cached
      return
    }
    if (!online || loadingMentionsChat === chatId) return
    loadingMentionsChat = chatId
    try {
      const info = await getGroupInfo(chatId)
      if (!info) return
      const selfJID = chatsStore.selfJID
      const selfIDs = chatsStore.selfIDs
      const list = (info.participants ?? [])
        .filter((p) => {
          const user = p.jid.split('@')[0]
          return p.jid !== selfJID && !selfIDs.includes(user)
        })
        .map((p) => ({ ...p, name: p.name.replace(/ \(You\)$/, '') }))
      groupParticipantsCache.set(chatId, list)
      if (chatsStore.activeChatId === chatId) {
        mentionParticipants = list
      }
    } catch {
      // Ignore transient group info failures
    } finally {
      if (loadingMentionsChat === chatId) loadingMentionsChat = null
    }
  }

  function updateMentionTrigger(): void {
    if (!chatsStore.activeChat?.isGroup || !textareaEl) {
      mentionQuery = null
      mentionRange = null
      return
    }
    const caret = textareaEl.selectionStart ?? text.length
    const before = text.slice(0, caret)
    const match = before.match(/(^|[\s(])@([^\s@]*)$/)
    if (!match || match.index === undefined) {
      mentionQuery = null
      mentionRange = null
      return
    }
    mentionRange = { start: match.index + match[1].length, end: caret }
    mentionQuery = match[2]
    mentionIndex = 0
    if (chatsStore.activeChatId) void loadGroupParticipants(chatsStore.activeChatId)
  }

  async function selectMention(p: wa.GroupParticipantInfo): Promise<void> {
    if (!mentionRange) return
    const { start, end } = mentionRange
    const insert = `@${p.name} `
    text = text.slice(0, start) + insert + text.slice(end)
    pendingMentions.set(p.name, p.jid)
    mentionQuery = null
    mentionRange = null
    await tick()
    const nextCaret = start + insert.length
    textareaEl?.focus()
    textareaEl?.setSelectionRange(nextCaret, nextCaret)
    resizeTextarea()
  }

  function escapeRegExp(s: string): string {
    return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  }

  function encodeMentions(raw: string): string {
    if (pendingMentions.size === 0 || !raw.includes('@')) return raw
    let out = raw
    const entries = Array.from(pendingMentions.entries()).sort((a, b) => b[0].length - a[0].length)
    for (const [name, jid] of entries) {
      const user = jid.split('@')[0]
      if (!user) continue
      const re = new RegExp(`@${escapeRegExp(name)}(?=$|[\\s.,!?:;\\)\\]])`, 'g')
      out = out.replace(re, `@${user}`)
    }
    return out
  }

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
    // scrollHeight leaves out the borders, which box-sizing counts.
    el.style.height = `${Math.min(el.scrollHeight + el.offsetHeight - el.clientHeight, 140)}px`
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
    updateMentionTrigger()
    if (text.trim().length > 0) {
      notifyTyping()
    } else {
      stopTyping(chatsStore.activeChatId)
    }
  }

  async function insertEmoji(emoji: string): Promise<void> {
    const start = textareaEl?.selectionStart ?? text.length
    const end = textareaEl?.selectionEnd ?? start
    text = text.slice(0, start) + emoji + text.slice(end)
    await tick()
    textareaEl?.setSelectionRange(start + emoji.length, start + emoji.length)
    handleInput()
  }

  function closeEmoji(): void {
    emojiOpen = false
    textareaEl?.focus()
  }

  // Put a message that failed to send back where it was typed, after anything written since.
  function restoreUnsent(
    chatId: string | null,
    payload: string,
    replyTarget: store.Message | null,
    savedMentions: Map<string, string>,
  ): void {
    if (!chatId) return
    const join = (current: string) => (current.trim() ? `${current}\n${payload}` : payload)
    if (chatsStore.activeChatId !== chatId) {
      drafts.set(chatId, join(drafts.get(chatId) ?? ''))
      const existing = draftMentions.get(chatId) ?? new Map<string, string>()
      for (const [k, v] of savedMentions) existing.set(k, v)
      if (existing.size > 0) draftMentions.set(chatId, existing)
      return
    }
    text = join(text)
    for (const [k, v] of savedMentions) pendingMentions.set(k, v)
    if (replyTarget && !chatsStore.replyTo) chatsStore.setReplyTo(replyTarget)
    queueMicrotask(resizeTextarea)
  }

  async function submit(): Promise<void> {
    if (!canSend || voiceOpen) return
    const payload = text
    const encoded = encodeMentions(payload)
    const savedMentions = new Map(pendingMentions)
    const chatId = chatsStore.activeChatId
    const hasFile = chatsStore.pendingAttachment !== null

    if (!hasFile) {
      const preview = !composerLinkDismissed
      const replyTarget = chatsStore.replyTo
      const replyId = replyTarget?.id ?? ''
      text = ''
      pendingMentions.clear()
      mentionQuery = null
      mentionRange = null
      if (chatId) {
        drafts.delete(chatId)
        draftMentions.delete(chatId)
      }
      if (chatsStore.replyTo) chatsStore.setReplyTo(null)
      composerLinkURL = null
      composerLinkDismissed = false
      stopTyping(chatId)
      queueMicrotask(() => {
        resizeTextarea()
        textareaEl?.focus()
      })
      if (!(await chatsStore.sendText(encoded, replyId, preview))) {
        restoreUnsent(chatId, payload, replyTarget, savedMentions)
      }
      return
    }

    const videoMeta = pendingVideoMeta ? { ...pendingVideoMeta, gifPlayback: sendAsGif } : (sendAsGif ? { gifPlayback: true } : undefined)
    if (chatsStore.sendPendingAttachment(encoded, videoMeta)) {
      stopTyping(chatId)
      text = ''
      pendingVideoMeta = null
      sendAsGif = false
      videoEditorOpen = false
      pendingMentions.clear()
      mentionQuery = null
      mentionRange = null
      if (chatId) {
        drafts.delete(chatId)
        draftMentions.delete(chatId)
      }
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
    // Keys pressed while an IME is composing belong to the IME.
    if (e.isComposing || e.keyCode === 229) return
    if (mentionQuery !== null && filteredMentions.length > 0) {
      if (e.key === 'ArrowDown') {
        e.preventDefault()
        mentionIndex = (mentionIndex + 1) % filteredMentions.length
        return
      }
      if (e.key === 'ArrowUp') {
        e.preventDefault()
        mentionIndex = (mentionIndex - 1 + filteredMentions.length) % filteredMentions.length
        return
      }
      if ((e.key === 'Enter' && !e.shiftKey) || e.key === 'Tab') {
        e.preventDefault()
        void selectMention(filteredMentions[mentionIndex])
        return
      }
      if (e.key === 'Escape') {
        e.preventDefault()
        mentionQuery = null
        mentionRange = null
        return
      }
    }
    if (e.key === 'Escape') {
      if (emojiOpen) {
        e.preventDefault()
        emojiOpen = false
        return
      }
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
  let videoEditorOpen = $state(false)
  let sendAsGif = $state(false)
  let pendingVideoMeta = $state<OutgoingVideoMeta | null>(null)

  function captureVideoPreviewMeta(el: HTMLVideoElement): void {
    const width = el.videoWidth || 0
    const height = el.videoHeight || 0
    const duration = Number.isFinite(el.duration) && el.duration > 0 ? Math.max(1, Math.round(el.duration)) : 0
    let thumbnail = ''
    if (width > 0 && height > 0) {
      try {
        const scale = Math.min(1, 320 / Math.max(width, height))
        const c = document.createElement('canvas')
        c.width = Math.max(1, Math.round(width * scale))
        c.height = Math.max(1, Math.round(height * scale))
        const ctx = c.getContext('2d')
        if (ctx) {
          ctx.drawImage(el, 0, 0, c.width, c.height)
          const dataUrl = c.toDataURL('image/jpeg', 0.72)
          const comma = dataUrl.indexOf(',')
          if (comma > 0) thumbnail = dataUrl.slice(comma + 1)
        }
      } catch {
        // Ignore canvas capture errors
      }
    }
    pendingVideoMeta = { width, height, duration, thumbnail }
  }

  function openPreview(node: HTMLDialogElement) {
    node.showModal()
    return { destroy() { node.close() } }
  }

  $effect(() => {
    const file = chatsStore.pendingAttachment
    previewFailed = false
    pendingVideoMeta = null
    sendAsGif = false
    videoEditorOpen = false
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
          if (pendingMentions.size > 0) draftMentions.set(prevChatId, new Map(pendingMentions))
          else draftMentions.delete(prevChatId)
        } else {
          drafts.delete(prevChatId)
          draftMentions.delete(prevChatId)
        }
        text = current ? (drafts.get(current) ?? '') : ''
        pendingMentions = current ? new Map(draftMentions.get(current) ?? []) : new Map()
        mentionParticipants = current ? (groupParticipantsCache.get(current) ?? []) : []
        mentionQuery = null
        mentionRange = null
        favorites = null
        emojiOpen = false
        makerOpen = false
        voiceOpen = false
        stopTyping(prevChatId)
        queueMicrotask(resizeTextarea)
      }
      prevChatId = current
      if (current && chatsStore.activeChat?.isGroup) {
        void loadGroupParticipants(current)
      }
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
      <button type="button" class="reply-close" aria-label="Dismiss error" onclick={() => (chatsStore.sendError = null)}>×</button>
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
    {@const isVideoAttachment = file.type.startsWith('video/') || /\.(mp4|webm|mov|m4v|mkv)$/i.test(file.name)}
    <dialog class="attachment-preview" use:openPreview aria-label="Attachment preview"
      oncancel={(e) => { e.preventDefault(); if (!videoEditorOpen) chatsStore.clearPendingAttachment() }}>
      <h2>Review attachment</h2>
      {#if previewUrl && !previewFailed}
        {#if file.type.startsWith('image/')}
          <img src={previewUrl} alt={file.name} onerror={() => previewFailed = true} />
        {:else if isVideoAttachment}
          <!-- svelte-ignore a11y_media_has_caption -->
          <video
            src={previewUrl}
            controls
            preload="auto"
            onloadeddata={(e) => captureVideoPreviewMeta(e.currentTarget)}
            onerror={() => previewFailed = true}
          ></video>
        {/if}
      {/if}
      {#if previewFailed}<p>Preview unavailable for this format.</p>{/if}
      <div class="attachment-meta-row">
        <div>
          <strong>{file.name}</strong>
          <small>
            {formatFileSize(file.size)}{#if pendingVideoMeta?.width && pendingVideoMeta?.height} · {pendingVideoMeta.width}×{pendingVideoMeta.height}{/if}
          </small>
        </div>
        {#if isVideoAttachment && !previewFailed}
          <div class="video-actions">
            <label class="gif-toggle">
              <input type="checkbox" bind:checked={sendAsGif} />
              GIF
            </label>
            <button type="button" class="edit-video-btn" onclick={() => (videoEditorOpen = true)}>Edit video</button>
          </div>
        {/if}
      </div>
      <textarea aria-label="Attachment caption" placeholder="Add a caption" bind:value={text}></textarea>
      {#if chatsStore.preview}<AttachmentProgress transfer={chatsStore.preview} />{/if}
      <footer>
        <button onclick={() => chatsStore.clearPendingAttachment()}>Cancel</button>
        {#if chatsStore.preview?.phase === 'failed'}
          <button onclick={() => chatsStore.preview && chatsStore.retryTransfer(chatsStore.preview)}>Retry upload</button>
        {/if}
        <button disabled={!canSend || voiceOpen || chatsStore.preview?.phase === 'failed'} onclick={submit}>Send</button>
      </footer>
      {#if videoEditorOpen && isVideoAttachment}
        <VideoEditor
          {file}
          onApply={(edited) => {
            videoEditorOpen = false
            chatsStore.setPendingFile(edited)
          }}
          onClose={() => (videoEditorOpen = false)}
        />
      {/if}
    </dialog>
  {/if}

  {#if !voiceOpen && composerLinkURL && !composerLinkDismissed && !chatsStore.pendingAttachment}
    <div class="link-preview-bar">
      <div class="link-preview-inner">
        <LinkPreviewCard url={composerLinkURL} compact autoLoad />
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
    <section class="favorites" aria-label="Stickers">
      <header>
      <strong>Stickers</strong>
      <button type="button" class="text-btn" disabled={syncingStickers} onclick={syncStickers}>
        {syncingStickers ? 'Syncing…' : 'Sync'}
      </button>
      <button type="button" class="text-btn" onclick={() => (makerOpen = true)}>Create sticker</button>
      <button type="button" class="reply-close" aria-label="Close stickers" onclick={() => favorites = null}>×</button>
      </header>
      <div class="sticker-scroll">
      {#if ownStickers.length}
        <h4>Yours</h4>
        <div class="sticker-grid">
          {#each ownStickers as id (id)}
            {#if stickerToDelete === id}
              <div class="confirm-delete">
                <button type="button" class="danger" onclick={() => removeOwnSticker(id)}>Delete</button>
                <button type="button" onclick={() => (stickerToDelete = null)}>Keep</button>
              </div>
            {:else}
              <div class="own-sticker">
                <button type="button" aria-label="Send your sticker" onclick={() => sendSticker(id, 'own')}>
                  <img loading="lazy" src={'/media/own-sticker?id=' + id} alt="Sticker" />
                </button>
                <button type="button" class="delete-sticker" title="Delete sticker" aria-label="Delete sticker"
                  onclick={() => (stickerToDelete = id)}>×</button>
              </div>
            {/if}
          {/each}
        </div>
      {/if}
      <h4>Favorites</h4>
      <div class="sticker-grid">
        {#await favorites}
          <span>Loading favorites…</span>
        {:then ids}
          {#each ids as id (id)}
            {#if failedPreviews[id]}
              <button type="button" class="sticker-retry" title="Couldn't load this sticker. Click to try again" onclick={() => {
                previewAttempts[id] = (previewAttempts[id] ?? 0) + 1
                failedPreviews[id] = false
              }}>Couldn't load. Retry</button>
            {:else}
              <button type="button" aria-label="Send favorite sticker" onclick={() => sendSticker(id, 'favorite')}>
                <img loading="lazy" src={'/media/favorite?id=' + encodeURIComponent(id) + '&attempt=' + (previewAttempts[id] ?? 0)}
                  alt="Sticker" onerror={() => failedPreviews[id] = true} />
              </button>
            {/if}
          {:else}
            <span>No favorite stickers synced. Try clicking Sync.</span>
          {/each}
        {:catch}
          <button type="button" onclick={() => favorites = listFavoriteStickers()}>Couldn’t load favorites. Retry</button>
        {/await}
      </div>
      {#if recentStickers.length}
        <h4>Recent</h4>
        <div class="sticker-grid">
          {#each recentStickers as id (id)}
            {@const key = 'recent:' + id}
            {#if failedPreviews[key]}
              <button type="button" class="sticker-retry" title="Couldn't load this sticker. Click to try again" onclick={() => {
                previewAttempts[key] = (previewAttempts[key] ?? 0) + 1
                failedPreviews[key] = false
              }}>Couldn't load. Retry</button>
            {:else}
              <button type="button" aria-label="Send recent sticker" onclick={() => sendSticker(id, 'recent')}>
                <img loading="lazy" src={'/media/recent-sticker?id=' + encodeURIComponent(id) + '&attempt=' + (previewAttempts[key] ?? 0)}
                  alt="Sticker" onerror={() => failedPreviews[key] = true} />
              </button>
            {/if}
          {/each}
        </div>
      {/if}
      </div>
    </section>
  {/if}
  {#if makerOpen}
    <StickerMaker onSaved={stickerSaved} onClose={() => (makerOpen = false)} />
  {/if}
  {#if emojiOpen && !voiceOpen}
    <EmojiPicker onPick={insertEmoji} onClose={closeEmoji} />
  {/if}
  {#if mentionQuery !== null && filteredMentions.length > 0 && !voiceOpen}
    <div class="mention-popup" role="listbox" aria-label="Mention participant">
      {#each filteredMentions as p, i (p.jid)}
        <button
          type="button"
          class="mention-item"
          class:active={i === mentionIndex}
          role="option"
          aria-selected={i === mentionIndex}
          onmousedown={(e) => e.preventDefault()}
          onclick={() => void selectMention(p)}
        >
          <Avatar jid={p.jid} label={p.name} size={24} />
          <span class="mention-name">{p.name}</span>
          {#if p.phone && p.phone !== p.name}
            <span class="mention-phone">{p.phone}</span>
          {/if}
        </button>
      {/each}
    </div>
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
      title="Attach image or file (you can also paste or drop one)"
      aria-label="Attach image or file"
      disabled={!online || chatsStore.uploadingMedia || chatsStore.activeChatId === null}
      onclick={() => { pickerChat = chatsStore.activeChatId; picker.click() }}
    >
      <Icon name="paperclip" size={21} />
    </button>

    <button type="button" class="attach-btn" title="Emoji" aria-label="Choose an emoji"
      disabled={chatsStore.uploadingMedia || !chatsStore.activeChatId}
      aria-expanded={emojiOpen} onclick={() => {
        favorites = null
        emojiOpen = !emojiOpen
        textareaEl?.focus()
      }}>
      <Icon name="smile" size={21} />
    </button>

    <button type="button" class="attach-btn" title="Send a sticker" aria-label="Send a sticker"
      disabled={!online || chatsStore.uploadingMedia || !chatsStore.activeChatId}
      aria-expanded={favorites !== null} onclick={toggleStickers}>
      <svg width="21" height="21" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true">
        <path d="M14 21H6a3 3 0 0 1-3-3V6a3 3 0 0 1 3-3h12a3 3 0 0 1 3 3v8l-7 7Zm0 0v-4a3 3 0 0 1 3-3h4"/>
      </svg>
    </button>

    <textarea
      bind:this={textareaEl}
      bind:value={text}
      oninput={handleInput}
      onkeydown={handleKeydown}
      onkeyup={updateMentionTrigger}
      onclick={updateMentionTrigger}
      onpaste={handlePaste}
      rows="1"
      disabled={chatsStore.uploadingMedia}
      aria-label="Message"
      placeholder={online ? 'Type a message' : 'Offline. You can still write a draft'}
    ></textarea>

    <button type="button" class="attach-btn" bind:this={microphoneButton}
      title="Record voice message" aria-label="Record voice message"
      disabled={chatsStore.uploadingMedia || !online || !chatsStore.activeChatId}
      onclick={() => { favorites = null; emojiOpen = false; chatsStore.sendError = null; voiceOpen = true }}>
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
  .favorites { padding: 2px 4px; }
  .favorites header { display: flex; align-items: center; gap: 8px; }
  .favorites strong { margin-right: auto; font-size: 13px; }
  .text-btn { padding: 4px 8px; border-radius: var(--radius-sm); font-size: 12.5px; font-weight: 600; color: var(--accent-text); }
  .text-btn:hover { background: var(--bg-hover); }
  .sticker-grid button { padding: 4px; border-radius: var(--radius-sm); }
  .sticker-grid button:hover { background: var(--bg-hover); }
  .sticker-grid .sticker-retry { width: 72px; height: 72px; border: 1px dashed var(--border-strong); font-size: 11px; line-height: 1.3; color: var(--text-secondary); }
  .sticker-scroll { max-height: min(240px, 36vh); overflow-y: auto; padding-top: 8px; }
  .sticker-scroll h4 { margin: 0 0 4px; font-size: 11.5px; font-weight: 600; color: var(--text-secondary); }
  .sticker-scroll .sticker-grid + h4 { margin-top: 10px; }
  .sticker-grid { display: flex; flex-wrap: wrap; gap: 6px; }
  .own-sticker { position: relative; }
  .own-sticker .delete-sticker { position: absolute; top: 0; right: 0; width: 20px; height: 20px; padding: 0; border-radius: 50%; border: 1px solid var(--border-strong); background: var(--bg-panel); color: var(--text-primary); font-size: 14px; line-height: 1; opacity: 0; transition: opacity 120ms ease; }
  .own-sticker:hover .delete-sticker, .delete-sticker:focus-visible { opacity: 1; }
  .confirm-delete { display: flex; flex-direction: column; justify-content: center; gap: 4px; width: 72px; height: 72px; }
  .confirm-delete button { border: 1px solid var(--border-strong); font-size: 11.5px; color: var(--text-primary); }
  .confirm-delete .danger { color: var(--danger); }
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
    color: var(--accent-text);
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
    display: block; width: auto; max-width: 100%; max-height: min(45vh, calc(100vh - 350px)); margin: 0 auto; object-fit: contain; background: #111; border-radius: var(--radius-sm);
  }
  .attachment-meta-row { display: flex; align-items: center; justify-content: space-between; gap: 10px; }
  .attachment-meta-row > div:first-child { display: flex; flex-direction: column; min-width: 0; }
  .video-actions { display: flex; align-items: center; gap: 10px; flex-shrink: 0; }
  .gif-toggle { display: flex; align-items: center; gap: 4px; font-size: 12.5px; color: var(--text-secondary); cursor: pointer; }
  .attachment-preview .edit-video-btn {
    padding: 5px 12px; border: 1px solid var(--border-strong); border-radius: var(--radius-sm);
    background: var(--bg-panel); color: var(--text-primary); font-size: 12.5px; font-weight: 600;
  }
  .attachment-preview .edit-video-btn:hover { background: var(--bg-hover); }
  .attachment-preview textarea { resize: vertical; padding: 8px; color: inherit; background: var(--bg-hover); }
  .attachment-preview footer { display: flex; gap: 8px; justify-content: flex-end; }
  .attachment-preview button { padding: 7px 16px; border-radius: var(--radius-sm); }
  .attachment-preview button:hover:not(:disabled) { background: var(--bg-hover); }
  .attachment-preview button:last-child { background: var(--accent); color: var(--on-accent); font-weight: 600; }
  .attachment-preview button:last-child:hover:not(:disabled) { background: var(--accent-hover); }
  .attachment-preview button:disabled { opacity: 0.45; cursor: default; }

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
    border-color: var(--accent);
  }

  textarea::placeholder {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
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
    color: var(--on-accent);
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

  .mention-popup {
    display: flex;
    flex-direction: column;
    gap: 2px;
    max-height: 220px;
    overflow-y: auto;
    padding: 4px;
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-md);
    background-color: var(--bg-panel);
    box-shadow: 0 6px 20px rgba(0, 0, 0, 0.35);
  }

  .mention-item {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    text-align: left;
    transition: background-color 100ms ease;
  }

  .mention-item:hover,
  .mention-item.active {
    background-color: var(--bg-hover);
  }

  .mention-name {
    font-size: 13px;
    font-weight: 500;
    color: var(--text-primary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .mention-phone {
    margin-left: auto;
    font-size: 11.5px;
    color: var(--text-secondary);
    flex-shrink: 0;
  }
</style>
