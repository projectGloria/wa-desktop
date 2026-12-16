<script lang="ts">
  import type { store } from '../../../wailsjs/go/models'
  import { mediaFileUrl, mediaThumbUrl, openExternalURL } from '../api/wa'
  import { replyAuthorFallback, formatJidLabel, formatTime, senderColor } from '../utils/format'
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
    onOpenLightbox?: (url: string, caption: string) => void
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

<div
  class="msg-row"
  class:from-me={message.fromMe}
  class:grouped
  class:has-reactions={reactionGroups.length > 0}
  onmouseleave={() => {
    reactPickerOpen = false
    deleteMenuOpen = false
  }}
  role="presentation"
>
  {#if message.fromMe && !message.deleted}
    <div class="actions">
      {#if onDelete}
        <div class="popover-anchor">
          <button
            type="button"
            class="action-btn"
            title="Delete"
            aria-label="Delete message"
            onclick={() => {
              deleteMenuOpen = !deleteMenuOpen
              reactPickerOpen = false
            }}
          >
            🗑
          </button>
          {#if deleteMenuOpen}
            <div class="mini-menu right">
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
            onclick={() => {
              reactPickerOpen = !reactPickerOpen
              deleteMenuOpen = false
            }}
          >
            ☺
          </button>
          {#if reactPickerOpen}
            <div class="emoji-bar right">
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
          ℹ
        </button>
      {/if}
      {#if onForward}
        <button
          type="button"
          class="action-btn"
          title="Forward"
          aria-label="Forward message"
          onclick={() => onForward(message)}
        >
          ↪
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
          ↩
        </button>
      {/if}
    </div>
  {/if}

  <div class="bubble-wrap" class:from-me={message.fromMe}>
    <div class="bubble" class:from-me={message.fromMe} class:grouped class:sticker={isSticker}>
      {#if showSender}
        <div class="sender" style:color={senderColor(message.senderJid)}>
          {senderLabel}
        </div>
      {/if}

      {#if message.replyToId}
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
                      onclick={(e) => {
                        e.preventDefault()
                        e.stopPropagation()
                        void openExternalURL(seg.href)
                      }}>{seg.text}</a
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
        <p class="body deleted">This message was deleted</p>
      {:else}
        {#if isMedia}
          <MediaContent {message} {onOpenLightbox} {onMediaLoaded} />
        {/if}
        {#if showBody}
          <p class="body">
            {#each bodySegments as seg}
              {#if seg.kind === 'mention'}
                <span class="mention" class:self={seg.isSelf}>{seg.label}</span>
              {:else if seg.kind === 'link'}
                <a
                  class="msg-link"
                  href={seg.href}
                  onclick={(e) => {
                    e.preventDefault()
                    void openExternalURL(seg.href)
                  }}>{seg.text}</a
                >
              {:else}
                {seg.text}
              {/if}
            {/each}
          </p>
        {/if}
        {#each bodyLinks as href (href)}
          <LinkPreviewCard url={href} onLoaded={onMediaLoaded} />
        {/each}
      {/if}

      <div class="meta">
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
      </div>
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
    <div class="actions">
      {#if onReply}
        <button
          type="button"
          class="action-btn"
          title="Reply"
          aria-label="Reply to message"
          onclick={() => onReply(message)}
        >
          ↩
        </button>
      {/if}
      {#if onReact}
        <div class="popover-anchor">
          <button
            type="button"
            class="action-btn"
            title="React"
            aria-label="React to message"
            onclick={() => {
              reactPickerOpen = !reactPickerOpen
              deleteMenuOpen = false
            }}
          >
            ☺
          </button>
          {#if reactPickerOpen}
            <div class="emoji-bar left">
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
            onclick={() => {
              deleteMenuOpen = !deleteMenuOpen
              reactPickerOpen = false
            }}
          >
            🗑
          </button>
          {#if deleteMenuOpen}
            <div class="mini-menu left">
              <button type="button" onclick={() => chooseDelete(false)}>Delete for me</button>
            </div>
          {/if}
        </div>
      {/if}
      {#if onForward}
        <button
          type="button"
          class="action-btn"
          title="Forward"
          aria-label="Forward message"
          onclick={() => onForward(message)}
        >
          ↪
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
          ℹ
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
    padding: 5px 20px 4px;
  }

  .msg-row.grouped {
    padding-top: 2px;
  }

  .msg-row.has-reactions {
    padding-bottom: 8px;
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

  .bubble {
    max-width: 100%;
    min-width: 84px;
    padding: 6px 10px 5px;
    border-radius: 8px;
    background-color: var(--bubble-in);
    color: var(--text-primary);
    user-select: text;
    box-shadow: 0 1px 0.5px rgba(0, 0, 0, 0.18);
  }

  .bubble.from-me {
    background-color: var(--bubble-out);
  }

  .bubble.sticker {
    background-color: transparent;
    box-shadow: none;
    padding: 2px 4px;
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
    margin: 2px 0 6px;
    padding: 5px 8px;
    border-left: 3px solid var(--accent);
    border-radius: 4px;
    background-color: rgba(0, 0, 0, 0.12);
    font-size: 12px;
    display: flex;
    flex-direction: column;
    gap: 6px;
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
    background-color: rgba(0, 0, 0, 0.22);
  }

  .msg-link {
    color: #53bdeb;
    text-decoration: underline;
    word-break: break-all;
  }

  .msg-link:hover {
    opacity: 0.85;
  }

  .quote-author {
    font-weight: 600;
    color: var(--text-primary);
    margin-bottom: 1px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .quote-preview {
    color: var(--text-secondary);
    white-space: pre-wrap;
    word-break: break-word;
    line-height: 1.4;
    display: -webkit-box;
    -webkit-line-clamp: 4;
    line-clamp: 4;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }

  .quote :global(.link-card) {
    max-width: 100%;
  }

  .body {
    margin: 0;
    font-size: 14px;
    line-height: 1.4;
    white-space: pre-wrap;
    word-break: break-word;
  }

  .body.deleted {
    font-style: italic;
    color: var(--text-secondary);
  }

  .mention {
    color: #53bdeb;
    font-weight: 600;
  }

  .mention.self {
    color: var(--accent);
    background-color: rgba(0, 168, 132, 0.16);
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
  }

  .edited {
    font-style: italic;
  }

  .ticks {
    font-size: 11px;
    letter-spacing: -0.06em;
  }

  .ticks.read {
    color: #53bdeb;
  }

  .ticks.failed {
    color: var(--danger);
    font-weight: 700;
    letter-spacing: 0;
  }
</style>
