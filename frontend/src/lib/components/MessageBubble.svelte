<script lang="ts">
  import type { store } from '../../../wailsjs/go/models'
  import { formatJidLabel, formatTime, senderColor } from '../utils/format'
  import MediaContent from './MediaContent.svelte'

  interface Props {
    message: store.Message
    isGroup: boolean
    grouped: boolean
    onReply?: (message: store.Message) => void
    onOpenLightbox?: (url: string, caption: string) => void
    onMediaLoaded?: () => void
  }

  let { message, isGroup, grouped, onReply, onOpenLightbox, onMediaLoaded }: Props = $props()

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
    message.replyToSender ? formatJidLabel(message.replyToSender) : 'Quoted message',
  )
</script>

<div class="msg-row" class:from-me={message.fromMe} class:grouped>
  {#if message.fromMe && onReply && !message.deleted}
    <button
      type="button"
      class="reply-btn"
      title="Reply"
      aria-label="Reply to message"
      onclick={() => onReply(message)}
    >
      ↩
    </button>
  {/if}

  <div class="bubble" class:from-me={message.fromMe} class:grouped class:sticker={isSticker}>
    {#if showSender}
      <div class="sender" style:color={senderColor(message.senderJid)}>
        {senderLabel}
      </div>
    {/if}

    {#if message.replyToId}
      <div class="quote" style:border-left-color={senderColor(message.replyToSender || message.replyToId)}>
        <div class="quote-author">{quoteAuthor}</div>
        <div class="quote-preview">{message.replyToPreview || 'Message'}</div>
      </div>
    {/if}

    {#if message.deleted}
      <p class="body deleted">This message was deleted</p>
    {:else}
      {#if isMedia}
        <MediaContent {message} {onOpenLightbox} {onMediaLoaded} />
      {/if}
      {#if showBody}
        <p class="body">{message.body}</p>
      {/if}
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

  {#if !message.fromMe && onReply && !message.deleted}
    <button
      type="button"
      class="reply-btn"
      title="Reply"
      aria-label="Reply to message"
      onclick={() => onReply(message)}
    >
      ↩
    </button>
  {/if}
</div>

<style>
  .msg-row {
    display: flex;
    align-items: center;
    justify-content: flex-start;
    gap: 6px;
    padding: 4px 20px 2px;
  }

  .msg-row.grouped {
    padding-top: 1px;
  }

  .msg-row.from-me {
    justify-content: flex-end;
  }

  .reply-btn {
    opacity: 0;
    width: 26px;
    height: 26px;
    border-radius: 50%;
    display: flex;
    align-items: center;
    justify-content: center;
    color: var(--text-secondary);
    font-size: 13px;
    flex-shrink: 0;
    transition: opacity 100ms ease, background-color 100ms ease, color 100ms ease;
  }

  .msg-row:hover .reply-btn,
  .reply-btn:focus-visible {
    opacity: 1;
  }

  .reply-btn:hover {
    background-color: var(--bg-elevated);
    color: var(--text-primary);
  }

  .bubble {
    max-width: min(68%, 560px);
    min-width: 84px;
    padding: 6px 10px 5px;
    border-radius: 8px;
    background-color: var(--bg-elevated);
    color: var(--text-primary);
    user-select: text;
    box-shadow: 0 1px 0.5px rgba(0, 0, 0, 0.25);
  }

  .bubble.from-me {
    background-color: #005c4b;
  }

  .bubble.sticker {
    background-color: transparent;
    box-shadow: none;
    padding: 2px 4px;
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
    background-color: rgba(0, 0, 0, 0.2);
    font-size: 12px;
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
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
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

  .meta {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 4px;
    margin-top: 2px;
    font-size: 11px;
    color: rgba(233, 237, 239, 0.62);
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
