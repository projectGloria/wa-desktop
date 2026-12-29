<script lang="ts">
  import type { store } from '../../../wailsjs/go/models'
  import { copyText, mediaFileUrl, mediaThumbUrl, openExternalURL, saveMediaAs, saveMessageSticker } from '../api/wa'
  import { chatsStore } from '../stores/chats.svelte'
  import { replyAuthorFallback, formatJidLabel, formatTime, senderColor } from '../utils/format'
  import { countOnlyEmoji } from '../utils/emoji'
  import { cleanLink, shortLinkText } from '../utils/link'
  import Icon from './Icon.svelte'
  import LinkPreviewCard from './LinkPreviewCard.svelte'
  import MediaContent from './MediaContent.svelte'

  const QUICK_EMOJIS = ['👍', '❤️', '😂', '😮', '😢', '🙏']

  interface Props {
    message: store.Message
    isGroup: boolean
    grouped: boolean
    selfJID?: string
    selfIDs?: string[]
    onReply?: (message: store.Message) => void
    onReact?: (message: store.Message, emoji: string) => void
    onDelete?: (message: store.Message, forEveryone: boolean) => void
    onForward?: (message: store.Message) => void
    onInfo?: (message: store.Message) => void
    onOpenLightbox: () => void
    onEdit: () => void
    onMediaLoaded?: () => void
  }

  let {
    message,
    isGroup,
    grouped,
    selfJID = '',
    selfIDs = [],
    onReply,
    onReact,
    onDelete,
    onForward,
    onInfo,
    onOpenLightbox,
    onEdit,
    onMediaLoaded,
  }: Props = $props()

  type TextSegment =
    | { kind: 'text'; text: string }
    | { kind: 'mention'; label: string; isSelf: boolean }
    | { kind: 'link'; text: string; href: string }

  const TOKEN_RE = /@(\d{7,20})|((?:https?:\/\/|www\.)[^\s<>"'\)\]]+)/gi

  function cleanLinkHref(raw: string): { text: string; href: string } {
    const text = raw.replace(/[.,;:!?]+$/, '')
    const href = text.toLowerCase().startsWith('www.') ? `https://${text}` : text
    return { text, href }
  }

  function tokenizeBody(
    raw: string,
    mentions: Record<string, string> | undefined,
    ownIds: string[],
    allowLinks = true,
  ): TextSegment[] {
    if (!raw) return [{ kind: 'text', text: '' }]
    const segs: TextSegment[] = []
    let last = 0
    for (const match of raw.matchAll(TOKEN_RE)) {
      const idx = match.index ?? 0
      if (match[1]) {
        const digits = match[1]
        const resolved = mentions?.[digits]
        if (!resolved) continue
        if (idx > last) segs.push({ kind: 'text', text: raw.slice(last, idx) })
        segs.push({ kind: 'mention', label: `@${resolved}`, isSelf: ownIds.includes(digits) })
        last = idx + match[0].length
      } else if (match[2] && allowLinks) {
        const { text, href } = cleanLinkHref(match[2])
        if (idx > last) segs.push({ kind: 'text', text: raw.slice(last, idx) })
        segs.push({ kind: 'link', text, href })
        last = idx + text.length
      }
    }
    if (last < raw.length) {
      segs.push({ kind: 'text', text: raw.slice(last) })
    }
    return segs
  }

  let bodySegments = $derived(tokenizeBody(message.body || '', message.mentions, selfIDs, true))
  let quoteSegments = $derived(
    tokenizeBody(message.replyToPreview || 'Message', message.mentions, selfIDs, true),
  )
  let quoteLink = $derived.by(() => {
    const seg = quoteSegments.find((s) => s.kind === 'link')
    return seg && seg.kind === 'link' ? seg.href : ''
  })
  let bodyLinks = $derived.by(() => {
    if (message.deleted || !message.body) return []
    const seen = new Set<string>()
    const out: string[] = []
    for (const seg of bodySegments) {
      if (seg.kind === 'link' && !seen.has(seg.href)) {
        seen.add(seg.href)
        out.push(seg.href)
      }
    }
    return out
  })

  let quoteThumbBroken = $state(false)
  let quoteThumbFallback = $state(false)
  let quoteThumbSrc = $derived.by(() => {
    if (!message.replyToId || quoteThumbBroken) return ''
    const rt = message.replyToType
    if (quoteThumbFallback) {
      return mediaThumbUrl(message.chatId, 'quote:' + message.id)
    }
    if (rt === 'sticker') {
      return mediaFileUrl(message.chatId, message.replyToId, true)
    }
    if (message.replyToHasThumb) {
      return mediaThumbUrl(message.chatId, message.replyToId)
    }
    if (rt === 'image' || rt === 'video' || rt === 'document') {
      return mediaThumbUrl(message.chatId, 'quote:' + message.id)
    }
    return ''
  })

  let reactPickerOpen = $state(false)
  let deleteMenuOpen = $state(false)
  let openBelow = $state(false)
  let alignRight = $state(false)
  let bubbleEl = $state<HTMLDivElement>()
  let vertical = $state(false)
  let edge = $state<'' | 'top' | 'bottom'>('')

  let copyMenuOpen = $state(false)
  let copyState = $state<'' | 'done' | 'failed'>('')
  let copyTimer: ReturnType<typeof setTimeout> | undefined

  async function copy(text: string): Promise<void> {
    copyMenuOpen = false
    try {
      await copyText(text)
      copyState = 'done'
    } catch {
      copyState = 'failed'
    }
    clearTimeout(copyTimer)
    copyTimer = setTimeout(() => (copyState = ''), 1500)
  }


  // The buttons follow the shape of the message: a column beside a tall or squarish one, a row beside a wide one.
  function orientActions(): void {
    if (!bubbleEl || reactPickerOpen || deleteMenuOpen || copyMenuOpen) return
    const { offsetWidth, offsetHeight } = bubbleEl
    vertical = offsetHeight >= actionsLength && offsetHeight >= offsetWidth * 0.8
  }

  // Popovers open upwards and towards the bubble unless the message pane would cut them off.
  function placePopover(e: MouseEvent): void {
    const button = e.currentTarget as HTMLElement
    const pane = button.closest('.msg-scroller')?.getBoundingClientRect()
    if (!pane) return
    const rect = button.getBoundingClientRect()
    const width = 200
    if (vertical) {
      // Beside the column, away from the bubble when there is room.
      alignRight = message.fromMe ? rect.left - width > pane.left : rect.right + width > pane.right
      edge = rect.top - pane.top < 40 ? 'top' : pane.bottom - rect.bottom < 40 ? 'bottom' : ''
      return
    }
    openBelow = rect.top - pane.top < 90
    alignRight = message.fromMe ? rect.right - width > pane.left : rect.left + width > pane.right
  }

  let showSender = $derived(isGroup && !message.fromMe && !grouped)
  let senderLabel = $derived(message.senderName || formatJidLabel(message.senderJid))
  let isSticker = $derived(message.type === 'sticker' && !message.deleted)
  let isMedia = $derived(
    message.type === 'image' ||
      message.type === 'video' ||
      message.type === 'audio' ||
      message.type === 'document' ||
      message.type === 'sticker',
  )
  let showBody = $derived(
    Boolean(message.body) &&
      !(message.type === 'document' && message.media?.fileName && message.body === message.media.fileName),
  )
  let plainText = $derived(
    showBody ? bodySegments.map((s) => (s.kind === 'mention' ? s.label : s.text)).join('') : '',
  )
  let copyable = $derived(!message.deleted && plainText.trim() !== '')
  let hasLinks = $derived(bodyLinks.length > 0)
  let copyTitle = $derived(
    copyState === 'done' ? 'Copied'
      : copyState === 'failed' ? 'Couldn’t copy. Try again'
        : hasLinks ? 'Copy' : 'Copy message',
  )

  let saving = $state(false)
  let savingSticker = $state(false)
  async function saveAttachment(): Promise<void> {
    saving = true
    try {
      if (await saveMediaAs(message.chatId, message.id)) chatsStore.showToast('Attachment saved')
    } catch (err) {
      chatsStore.showToast(`Could not save attachment: ${err instanceof Error ? err.message : String(err)}`, true)
    } finally {
      saving = false
    }
  }

  async function saveToStickers(): Promise<void> {
    savingSticker = true
    try {
      await saveMessageSticker(message.chatId, message.id)
      chatsStore.showToast('Sticker saved to Yours')
    } catch (err) {
      chatsStore.showToast(`Could not save sticker: ${err instanceof Error ? err.message : String(err)}`, true)
    } finally {
      savingSticker = false
    }
  }

  let editable = $state(false)
  $effect(() => {
    // Match whatsmeow.EditWindow. The backend checks eligibility again on save.
    const remaining = message.timestamp * 1000 + 20 * 60_000 - Date.now()
    const editableType =
      message.type === 'text' ||
      message.type === 'video' ||
      message.type === 'image' ||
      message.type === 'document'
    const eligible = message.fromMe && !message.deleted && editableType &&
      message.status !== 'failed' && message.status !== 'pending' && remaining > 0
    editable = eligible
    if (eligible) {
      const timer = setTimeout(() => (editable = false), remaining)
      return () => clearTimeout(timer)
    }
  })
  // 24px buttons with 2px gaps: a shorter bubble has no room for the column.
  let actionsLength = $derived(26 * (5 + Number(copyable) + Number(isMedia) + Number(editable)) - 2)
  // Emoji on their own stand free like a sticker. A reply keeps its bubble to hold the quote.
  let emojiCount = $derived(
    isMedia || message.deleted || message.replyToId ? 0 : countOnlyEmoji(message.body),
  )
  let inlineMeta = $derived(
    !isSticker && emojiCount === 0 && bodyLinks.length === 0 && (message.deleted || showBody),
  )
  let mediaOverlayMeta = $derived(
    !message.deleted && message.type === 'image' && !showBody && !message.replyToId && bodyLinks.length === 0,
  )
  let tightMedia = $derived(
    !message.deleted && (message.type === 'image' || message.type === 'video') && !message.replyToId,
  )
  let quoteAuthor = $derived(
    selfIDs.includes((message.replyToSender || '').split('@')[0])
      ? 'You'
      : message.replyToSenderName || replyAuthorFallback(message.replyToSender),
  )

  let reactionGroups = $derived.by(() => {
    const list = message.reactions ?? []
    if (list.length === 0) return []
    const byEmoji = new Map<string, { emoji: string; count: number; mine: boolean }>()
    for (const r of list) {
      const existing = byEmoji.get(r.emoji)
      const rUser = (r.senderJid || '').split('@')[0]
      const isMine = Boolean(
        (selfJID && r.senderJid === selfJID) || (rUser && selfIDs.includes(rUser)),
      )
      if (existing) {
        existing.count += 1
        if (isMine) existing.mine = true
      } else {
        byEmoji.set(r.emoji, { emoji: r.emoji, count: 1, mine: isMine })
      }
    }
    return Array.from(byEmoji.values())
  })

  function chooseEmoji(emoji: string): void {
    reactPickerOpen = false
    onReact?.(message, emoji)
  }

  function chooseDelete(forEveryone: boolean): void {
    deleteMenuOpen = false
    onDelete?.(message, forEveryone)
  }
</script>

{#snippet metaContent()}
  {#if message.edited}
    <span class="edited">edited</span>
  {/if}
  <span class="time">{formatTime(message.timestamp)}</span>
  {#if message.fromMe}
    <span
      class="ticks"
      class:read={message.status === 'read' || message.status === 'played'}
      class:failed={message.status === 'failed'}
      title={message.status || 'sent'}
    >
      {#if message.status === 'failed'}
        !
      {:else if message.status === 'pending'}
        ◷
      {:else if message.status === 'read' || message.status === 'played' || message.status === 'delivered'}
        ✓✓
      {:else}
        ✓
      {/if}
    </span>
  {/if}
{/snippet}

{#snippet saveButton()}
  {#if isSticker}
    <button
      type="button"
      class="action-btn"
      title={savingSticker ? 'Saving sticker…' : 'Save to your stickers'}
      aria-label={savingSticker ? 'Saving sticker' : 'Save to your stickers'}
      disabled={savingSticker}
      onclick={saveToStickers}
    >
      {#if savingSticker}…{:else}★{/if}
    </button>
  {/if}
  {#if isMedia}
    <button
      type="button"
      class="action-btn"
      title={saving ? 'Saving…' : 'Download attachment (Save as…)'}
      aria-label={saving ? 'Saving attachment' : 'Download attachment'}
      disabled={saving}
      onclick={saveAttachment}
    >
      {#if saving}…{:else}<Icon name="download" size={16} />{/if}
    </button>
  {/if}
{/snippet}

{#snippet copyButton()}
  {#if copyable}
    <div class="popover-anchor">
      <button
        type="button"
        class="action-btn"
        title={copyTitle}
        aria-label={copyTitle}
        onclick={(e) => {
          if (!hasLinks) {
            void copy(plainText)
            return
          }
          placePopover(e)
          copyMenuOpen = !copyMenuOpen
          reactPickerOpen = false
          deleteMenuOpen = false
        }}
      >
        <Icon name={copyState === 'done' ? 'check' : 'copy'} size={16} />
      </button>
      {#if copyMenuOpen}
        <div class="mini-menu" class:right={alignRight} class:left={!alignRight} class:below={openBelow && !vertical} class:edge-top={edge === 'top'} class:edge-bottom={edge === 'bottom'}>
          <button type="button" onclick={() => copy(message.body)}>Copy original message</button>
          {#each bodyLinks as link, i}
            <button type="button" onclick={() => copy(cleanLink(link))}>Copy clean link{bodyLinks.length > 1 ? ' ' + (i + 1) : ''}</button>
          {/each}
        </div>
      {/if}
    </div>
  {/if}
{/snippet}

<div
  class="msg-row"
  class:from-me={message.fromMe}
  class:grouped
  class:has-reactions={reactionGroups.length > 0}
  onmouseenter={orientActions}
  onfocusin={orientActions}
  onmouseleave={() => {
    reactPickerOpen = false
    deleteMenuOpen = false
    copyMenuOpen = false
  }}
  role="presentation"
>
  {#if message.fromMe && !message.deleted}
    <div class="actions" class:vertical style:--actions-length="{actionsLength}px">
      {#if editable}
        <button
          type="button"
          class="action-btn"
          title={message.type === 'text' ? 'Edit message' : 'Edit caption'}
          aria-label={message.type === 'text' ? 'Edit message' : 'Edit caption'}
          onclick={onEdit}
        >
          <Icon name="edit" size={16} />
        </button>
      {/if}
      {#if onDelete}
        <div class="popover-anchor">
          <button
            type="button"
            class="action-btn"
            title="Delete"
            aria-label="Delete message"
            onclick={(e) => {
              placePopover(e)
              deleteMenuOpen = !deleteMenuOpen
              copyMenuOpen = false
              reactPickerOpen = false
            }}
          >
            <Icon name="trash" size={16} />
          </button>
          {#if deleteMenuOpen}
            <div class="mini-menu" class:right={alignRight} class:left={!alignRight} class:below={openBelow && !vertical} class:edge-top={edge === 'top'} class:edge-bottom={edge === 'bottom'}>
              <button type="button" onclick={() => chooseDelete(false)}>Delete for me</button>
              <button type="button" class="danger" onclick={() => chooseDelete(true)}>
                Delete for everyone
              </button>
            </div>
          {/if}
        </div>
      {/if}
      {#if onReact}
        <div class="popover-anchor">
          <button
            type="button"
            class="action-btn"
            title="React"
            aria-label="React to message"
            onclick={(e) => {
              placePopover(e)
              reactPickerOpen = !reactPickerOpen
              copyMenuOpen = false
              deleteMenuOpen = false
            }}
          >
            <Icon name="smile" size={16} />
          </button>
          {#if reactPickerOpen}
            <div class="emoji-bar" class:right={alignRight} class:left={!alignRight} class:below={openBelow && !vertical} class:edge-top={edge === 'top'} class:edge-bottom={edge === 'bottom'}>
              {#each QUICK_EMOJIS as emoji (emoji)}
                <button type="button" onclick={() => chooseEmoji(emoji)}>{emoji}</button>
              {/each}
            </div>
          {/if}
        </div>
      {/if}
      {#if onInfo}
        <button
          type="button"
          class="action-btn"
          title="Message info"
          aria-label="Message info"
          onclick={() => onInfo(message)}
        >
          <Icon name="info" size={16} />
        </button>
      {/if}
      {@render copyButton()}
      {@render saveButton()}
      {#if onForward}
        <button
          type="button"
          class="action-btn"
          title="Forward"
          aria-label="Forward message"
          onclick={() => onForward(message)}
        >
          <Icon name="forward" size={16} />
        </button>
      {/if}
      {#if onReply}
        <button
          type="button"
          class="action-btn"
          title="Reply"
          aria-label="Reply to message"
          onclick={() => onReply(message)}
        >
          <Icon name="reply" size={16} />
        </button>
      {/if}
    </div>
  {/if}

  <div class="bubble-wrap" class:from-me={message.fromMe}>
    <div bind:this={bubbleEl} class="bubble" class:from-me={message.fromMe} class:grouped class:sticker={isSticker || emojiCount > 0} class:emoji-only={emojiCount > 0} class:tight-media={tightMedia}>
      {#if showSender}
        <div class="sender" style:color="color-mix(in srgb, {senderColor(message.senderJid)} var(--sender-mix), #000)">
          {senderLabel}
        </div>
      {/if}

      {#if message.replyToId && !message.deleted}
        <div
          class="quote"
          class:quote-has-link={Boolean(quoteLink && !quoteThumbSrc)}
          style:border-left-color={senderColor(message.replyToSender || message.replyToId)}
        >
          <div class="quote-top">
            <div class="quote-text">
              <div class="quote-author">{quoteAuthor}</div>
              <div class="quote-preview">
                {#each quoteSegments as seg}
                  {#if seg.kind === 'mention'}
                    <span class="mention" class:self={seg.isSelf}>{seg.label}</span>
                  {:else if seg.kind === 'link'}
                    <a
                      class="msg-link"
                      href={seg.href}
                  title={seg.href}
                      onclick={(e) => {
                        e.preventDefault()
                        e.stopPropagation()
                        void openExternalURL(seg.href)
                      }}>{shortLinkText(seg.href)}</a
                    >
                  {:else}
                    {seg.text}
                  {/if}
                {/each}
              </div>
            </div>
            {#if quoteThumbSrc}
              <img
                class="quote-thumb"
                src={quoteThumbSrc}
                alt=""
                loading="lazy"
                decoding="async"
                onerror={() => {
                  if (!quoteThumbFallback && message.replyToHasThumb && message.replyToType !== 'sticker') {
                    quoteThumbFallback = true
                  } else {
                    quoteThumbBroken = true
                  }
                }}
              />
            {/if}
          </div>
          {#if quoteLink && !quoteThumbSrc}
            <LinkPreviewCard url={quoteLink} onLoaded={onMediaLoaded} />
          {/if}
        </div>
      {/if}

      {#if message.deleted}
        <p class="body deleted">
          This message was deleted
          {#if inlineMeta}
            <span class="meta meta-inline">{@render metaContent()}</span>
          {/if}
        </p>
      {:else}
        {#if isMedia}
          <MediaContent {message} {onOpenLightbox} {onMediaLoaded} />
        {/if}
        {#if showBody}
          <p class="body" class:big={emojiCount > 0 && emojiCount <= 3}>
            {#each bodySegments as seg}
              {#if seg.kind === 'mention'}
                <span class="mention" class:self={seg.isSelf}>{seg.label}</span>
              {:else if seg.kind === 'link'}
                <a
                  class="msg-link"
                  href={seg.href}
                  title={seg.href}
                  onclick={(e) => {
                    e.preventDefault()
                    void openExternalURL(seg.href)
                  }}>{shortLinkText(seg.href)}</a
                >
              {:else}
                {seg.text}
              {/if}
            {/each}
            {#if inlineMeta}
              <span class="meta meta-inline">{@render metaContent()}</span>
            {/if}
          </p>
        {/if}
        {#each bodyLinks as href (href)}
          <LinkPreviewCard url={href} onLoaded={onMediaLoaded} />
        {/each}
      {/if}

      {#if !inlineMeta}
        <div class="meta" class:meta-overlay={mediaOverlayMeta}>
          {@render metaContent()}
        </div>
      {/if}
    </div>

    {#if reactionGroups.length > 0 && !message.deleted}
      <div class="reactions" class:from-me={message.fromMe}>
        {#each reactionGroups as rg (rg.emoji)}
          <button
            type="button"
            class="rxn-pill"
            class:mine={rg.mine}
            title={rg.mine ? 'Click to remove your reaction' : 'Click to react'}
            onclick={() => onReact?.(message, rg.emoji)}
          >
            <span>{rg.emoji}</span>
            {#if rg.count > 1}
              <span class="rxn-count">{rg.count}</span>
            {/if}
          </button>
        {/each}
      </div>
    {/if}
  </div>

  {#if !message.fromMe && !message.deleted}
    <div class="actions" class:vertical style:--actions-length="{actionsLength}px">
      {#if onReply}
        <button
          type="button"
          class="action-btn"
          title="Reply"
          aria-label="Reply to message"
          onclick={() => onReply(message)}
        >
          <Icon name="reply" size={16} />
        </button>
      {/if}
      {#if onReact}
        <div class="popover-anchor">
          <button
            type="button"
            class="action-btn"
            title="React"
            aria-label="React to message"
            onclick={(e) => {
              placePopover(e)
              reactPickerOpen = !reactPickerOpen
              copyMenuOpen = false
              deleteMenuOpen = false
            }}
          >
            <Icon name="smile" size={16} />
          </button>
          {#if reactPickerOpen}
            <div class="emoji-bar" class:right={alignRight} class:left={!alignRight} class:below={openBelow && !vertical} class:edge-top={edge === 'top'} class:edge-bottom={edge === 'bottom'}>
              {#each QUICK_EMOJIS as emoji (emoji)}
                <button type="button" onclick={() => chooseEmoji(emoji)}>{emoji}</button>
              {/each}
            </div>
          {/if}
        </div>
      {/if}
      {#if onDelete}
        <div class="popover-anchor">
          <button
            type="button"
            class="action-btn"
            title="Delete"
            aria-label="Delete message"
            onclick={(e) => {
              placePopover(e)
              deleteMenuOpen = !deleteMenuOpen
              copyMenuOpen = false
              reactPickerOpen = false
            }}
          >
            <Icon name="trash" size={16} />
          </button>
          {#if deleteMenuOpen}
            <div class="mini-menu" class:right={alignRight} class:left={!alignRight} class:below={openBelow && !vertical} class:edge-top={edge === 'top'} class:edge-bottom={edge === 'bottom'}>
              <button type="button" onclick={() => chooseDelete(false)}>Delete for me</button>
            </div>
          {/if}
        </div>
      {/if}
      {@render copyButton()}
      {@render saveButton()}
      {#if onForward}
        <button
          type="button"
          class="action-btn"
          title="Forward"
          aria-label="Forward message"
          onclick={() => onForward(message)}
        >
          <Icon name="forward" size={16} />
        </button>
      {/if}
      {#if onInfo}
        <button
          type="button"
          class="action-btn"
          title="Message info"
          aria-label="Message info"
          onclick={() => onInfo(message)}
        >
          <Icon name="info" size={16} />
        </button>
      {/if}
    </div>
  {/if}
</div>

<style>
  .msg-row {
    display: flex;
    align-items: center;
    justify-content: flex-start;
    gap: 4px;
    padding: 5px 20px 2px;
  }

  .msg-row.grouped {
    padding-top: 1px;
  }

  .msg-row.has-reactions {
    padding-bottom: 6px;
  }

  .msg-row.from-me {
    justify-content: flex-end;
  }

  .actions {
    display: flex;
    align-items: center;
    gap: 2px;
    opacity: 0;
    flex-shrink: 0;
    transition: opacity 100ms ease;
  }

  /* The margin keeps the width of the row layout, so the message never reflows on hover. */
  .actions.vertical {
    flex-direction: column;
    margin-right: calc(var(--actions-length) - 24px);
  }

  .msg-row.from-me .actions.vertical {
    margin: 0 0 0 calc(var(--actions-length) - 24px);
  }

  .msg-row:hover .actions,
  .actions:focus-within {
    opacity: 1;
  }

  .action-btn {
    width: 24px;
    height: 24px;
    border-radius: 50%;
    display: flex;
    align-items: center;
    justify-content: center;
    color: var(--text-secondary);
    font-size: 13px;
    transition: background-color 100ms ease, color 100ms ease;
  }

  .action-btn:hover {
    background-color: var(--bg-elevated);
    color: var(--text-primary);
  }

  .popover-anchor {
    position: relative;
  }

  .emoji-bar {
    position: absolute;
    bottom: 100%;
    margin-bottom: 4px;
    display: flex;
    align-items: center;
    gap: 2px;
    padding: 4px 6px;
    border-radius: 999px;
    background: var(--bg-panel);
    border: 1px solid var(--border-strong);
    box-shadow: 0 6px 20px rgba(0, 0, 0, 0.35);
    z-index: 20;
  }

  .emoji-bar.right {
    right: 0;
  }

  .emoji-bar.left {
    left: 0;
  }

  .emoji-bar button {
    width: 26px;
    height: 26px;
    border-radius: 50%;
    font-size: 15px;
    display: flex;
    align-items: center;
    justify-content: center;
  }

  .emoji-bar button:hover {
    background: var(--bg-hover);
  }

  .mini-menu {
    position: absolute;
    bottom: 100%;
    margin-bottom: 4px;
    min-width: 148px;
    padding: 4px;
    border-radius: 8px;
    background: var(--bg-panel);
    border: 1px solid var(--border-strong);
    box-shadow: 0 8px 24px rgba(0, 0, 0, 0.4);
    display: flex;
    flex-direction: column;
    z-index: 20;
  }

  .mini-menu.right {
    right: 0;
  }

  .mini-menu.left {
    left: 0;
  }

  .emoji-bar::after,
  .mini-menu::after {
    content: '';
    position: absolute;
    left: 0;
    right: 0;
    top: 100%;
    height: 8px;
  }

  .emoji-bar.below,
  .mini-menu.below {
    top: 100%;
    bottom: auto;
    margin: 4px 0 0;
  }

  .emoji-bar.below::after,
  .mini-menu.below::after {
    top: auto;
    bottom: 100%;
  }

  .vertical .emoji-bar,
  .vertical .mini-menu {
    top: 50%;
    bottom: auto;
    margin: 0 4px;
    transform: translateY(-50%);
  }

  .vertical .right {
    right: 100%;
  }

  .vertical .left {
    left: 100%;
  }

  .vertical .edge-top {
    top: 0;
    transform: none;
  }

  .vertical .edge-bottom {
    top: auto;
    bottom: 0;
    transform: none;
  }

  .vertical .emoji-bar::after,
  .vertical .mini-menu::after {
    display: none;
  }

  .mini-menu button {
    text-align: left;
    padding: 6px 10px;
    border-radius: 5px;
    font-size: 12px;
    color: var(--text-primary);
    white-space: nowrap;
  }

  .mini-menu button:hover {
    background: var(--bg-hover);
  }

  .mini-menu button.danger {
    color: var(--danger);
  }

  .bubble-wrap {
    max-width: min(68%, 560px);
    display: flex;
    flex-direction: column;
    align-items: flex-start;
  }

  .bubble-wrap.from-me {
    align-items: flex-end;
  }

  /* A preview card fills its bubble, so the bubble sets the width. */
  .bubble-wrap:has(:global(.link-card)) {
    width: min(330px, 68%);
    max-width: min(330px, 68%);
  }

  .bubble-wrap:has(:global(.link-card.compact)) {
    width: auto;
    min-width: min(260px, 68%);
    max-width: min(380px, 68%);
  }

  /* Narrow enough to show a vertical picture whole. */
  .bubble-wrap:has(:global(.link-card.tall)) {
    width: min(250px, 68%);
    max-width: min(250px, 68%);
  }

  .bubble-wrap:has(:global(.link-card)) .bubble {
    width: 100%;
    align-self: stretch;
  }

  .bubble {
    position: relative;
    max-width: 100%;
    min-width: 0;
    padding: 5px 9px 6px;
    border-radius: 10px;
    background-color: var(--bubble-in);
    color: var(--text-primary);
    user-select: text;
    box-shadow: 0 1px 0.5px rgba(0, 0, 0, 0.18);
  }

  .bubble:not(.grouped):not(.from-me):not(.sticker) {
    border-top-left-radius: 3px;
  }

  .bubble:not(.grouped).from-me:not(.sticker) {
    border-top-right-radius: 3px;
  }

  .bubble.tight-media {
    padding: 4px;
  }

  .bubble.tight-media .sender {
    padding: 2px 5px 3px;
    margin-bottom: 0;
  }

  .bubble.tight-media .body {
    padding: 4px 5px 1px;
  }

  .bubble.tight-media > .meta:not(.meta-overlay) {
    padding: 2px 5px 1px;
  }

  .bubble.from-me {
    background-color: var(--bubble-out);
    --text-secondary: var(--out-meta);
    --text-muted: var(--out-meta);
    --accent-text: var(--out-accent);
    --danger: var(--out-danger);
  }

  .bubble.sticker {
    background-color: transparent;
    box-shadow: none;
    padding: 2px 4px;
    --text-secondary: var(--text-primary);
  }

  .bubble.emoji-only {
    min-width: 0;
  }

  .bubble.emoji-only .body {
    font-size: 28px;
    line-height: 1.25;
  }

  .bubble.emoji-only .body.big {
    font-size: 44px;
  }

  .bubble.emoji-only.from-me .body {
    text-align: right;
  }

  .reactions {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    margin-top: 3px;
    padding: 0 4px;
    z-index: 2;
  }

  .rxn-pill {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    padding: 1px 6px;
    border-radius: 999px;
    background: var(--bg-panel);
    border: 1px solid var(--border-strong);
    font-size: 12px;
    line-height: 1.3;
    box-shadow: 0 1px 3px rgba(0, 0, 0, 0.25);
  }

  .rxn-pill.mine {
    border-color: var(--accent);
  }

  .rxn-count {
    font-size: 11px;
    color: var(--text-secondary);
  }

  .sender {
    font-size: 12px;
    font-weight: 600;
    margin-bottom: 2px;
  }

  .quote {
    margin: 0 0 4px;
    padding: 4px 8px;
    border-left: 3px solid var(--accent);
    border-radius: 6px;
    background-color: var(--tint);
    font-size: 12px;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .quote-top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .quote-text {
    flex: 1;
    min-width: 0;
  }

  .quote-thumb {
    width: 44px;
    height: 44px;
    border-radius: 4px;
    object-fit: cover;
    flex-shrink: 0;
    background-color: var(--tint-strong);
  }

  .msg-link {
    color: var(--link);
    text-decoration: underline;
    word-break: normal;
    overflow-wrap: anywhere;
  }

  .msg-link:hover {
    opacity: 0.85;
  }

  .quote-author {
    font-weight: 600;
    color: var(--text-primary);
    margin-bottom: 1px;
    line-height: 1.25;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .quote-preview {
    color: var(--text-secondary);
    white-space: pre-wrap;
    word-break: break-word;
    line-height: 1.3;
    display: -webkit-box;
    -webkit-line-clamp: 4;
    line-clamp: 4;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }

  .body {
    margin: 0;
    font-size: 14px;
    line-height: 1.38;
    white-space: pre-wrap;
    word-break: break-word;
  }

  .body::after {
    content: '';
    display: block;
    clear: both;
  }

  .body.deleted {
    font-style: italic;
    color: var(--text-secondary);
  }

  .mention {
    color: var(--link);
    font-weight: 600;
  }

  .mention.self {
    color: var(--accent-text);
    background-color: color-mix(in srgb, var(--accent) 16%, transparent);
    padding: 0 4px;
    border-radius: 4px;
  }

  .meta {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 4px;
    margin-top: 2px;
    font-size: 11px;
    color: var(--text-secondary);
    user-select: none;
  }

  .meta-inline {
    display: inline-flex;
    float: right;
    margin: 5px 0 -2px 10px;
    line-height: 1;
  }

  .meta-overlay {
    position: absolute;
    right: 8px;
    bottom: 8px;
    margin-top: 0;
    padding: 2px 6px;
    border-radius: 999px;
    background: rgba(0, 0, 0, 0.56);
    color: #fff;
    --link: #8ce0ff;
  }

  .edited {
    font-style: italic;
  }

  .ticks {
    font-size: 11px;
    letter-spacing: -0.06em;
  }

  .ticks.read {
    color: var(--link);
  }

  .ticks.failed {
    color: var(--danger);
    font-weight: 700;
    letter-spacing: 0;
  }
</style>
