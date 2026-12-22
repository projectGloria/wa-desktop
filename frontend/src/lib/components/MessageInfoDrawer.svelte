<script lang="ts">
  import { untrack } from 'svelte'
  import type { store } from '../../../wailsjs/go/models'
  import { getMessageInfo } from '../api/wa'
  import { dayKey, formatChatTimestamp, formatTime } from '../utils/format'
  import Avatar from './Avatar.svelte'

  interface Props {
    message: store.Message | null
    onClose: () => void
  }

  let { message, onClose }: Props = $props()

  let info = $state<store.MessageInfo | null>(null)
  let loading = $state(false)
  let error = $state('')
  let loadSeq = 0

  $effect(() => {
    const m = message
    if (!m) {
      info = null
      error = ''
      return
    }
    const seq = ++loadSeq
    untrack(() => {
      loading = true
      error = ''
      void (async () => {
        try {
          const res = await getMessageInfo(m.chatId, m.id)
          if (seq === loadSeq) info = res
        } catch (err) {
          if (seq === loadSeq) error = err instanceof Error ? err.message : String(err)
        } finally {
          if (seq === loadSeq) loading = false
        }
      })()
    })
  })

  function formatReceiptTime(ts?: number): string {
    if (!ts) return ''
    const todayKey = dayKey(Math.floor(Date.now() / 1000))
    if (dayKey(ts) === todayKey) return `Today ${formatTime(ts)}`
    return `${formatChatTimestamp(ts)} ${formatTime(ts)}`
  }

  let playedBy = $derived((info?.receipts ?? []).filter((r) => (r.playedAt ?? 0) > 0))
  let readBy = $derived((info?.receipts ?? []).filter((r) => (r.readAt ?? 0) > 0))
  let deliveredTo = $derived((info?.receipts ?? []).filter((r) => (r.deliveredAt ?? 0) > 0))
</script>

<svelte:window
  onkeydown={(e) => {
    if (!e.defaultPrevented && message && e.key === 'Escape') {
      e.preventDefault()
      onClose()
    }
  }}
/>

{#if message}
  <aside class="info-drawer" aria-label="Message info">
    <header class="drawer-head">
      <h3>Message info</h3>
      <button type="button" class="close-btn" aria-label="Close message info" onclick={onClose}>✕</button>
    </header>

    <div class="drawer-body">
      <div class="preview-card">
        <div class="preview-text">{message.body || `[${message.type}]`}</div>
        <div class="preview-meta">
          <span>{formatTime(message.timestamp)}</span>
          {#if message.edited}
            <span>· edited</span>
          {/if}
          {#if message.fromMe}
            <span>· {message.status || 'sent'}</span>
          {/if}
        </div>
      </div>

      {#if loading}
        <p class="status-note">Loading message info…</p>
      {:else if error}
        <p class="status-err">{error}</p>
      {:else if info}
        {#if info.fromMe}
          {#if playedBy.length > 0}
            <section class="section">
              <div class="section-title">Played by</div>
              {#each playedBy as r (r.userJid)}
                <div class="person-row">
                  <Avatar jid={r.userJid} label={r.displayName || r.userJid} size={34} />
                  <div class="person-meta">
                    <div class="person-name">{r.displayName || r.userJid}</div>
                    <div class="person-time">{formatReceiptTime(r.playedAt)}</div>
                  </div>
                </div>
              {/each}
            </section>
          {/if}

          <section class="section">
            <div class="section-title">Read by</div>
            {#if readBy.length === 0}
              <p class="empty-note">
                {info.status === 'read' || info.status === 'played'
                  ? 'Read (timestamp unavailable for older message)'
                  : 'Not read yet'}
              </p>
            {:else}
              {#each readBy as r (r.userJid)}
                <div class="person-row">
                  <Avatar jid={r.userJid} label={r.displayName || r.userJid} size={34} />
                  <div class="person-meta">
                    <div class="person-name">{r.displayName || r.userJid}</div>
                    <div class="person-time">{formatReceiptTime(r.readAt)}</div>
                  </div>
                </div>
              {/each}
            {/if}
          </section>

          <section class="section">
            <div class="section-title">Delivered to</div>
            {#if deliveredTo.length === 0}
              <p class="empty-note">
                {info.status === 'delivered' || info.status === 'read' || info.status === 'played'
                  ? 'Delivered (timestamp unavailable for older message)'
                  : 'Not delivered yet'}
              </p>
            {:else}
              {#each deliveredTo as r (r.userJid)}
                <div class="person-row">
                  <Avatar jid={r.userJid} label={r.displayName || r.userJid} size={34} />
                  <div class="person-meta">
                    <div class="person-name">{r.displayName || r.userJid}</div>
                    <div class="person-time">{formatReceiptTime(r.deliveredAt)}</div>
                  </div>
                </div>
              {/each}
            {/if}
          </section>
        {/if}

        <section class="section">
          <div class="section-title">Reactions ({info.reactions.length})</div>
          {#if info.reactions.length === 0}
            <p class="empty-note">No reactions yet</p>
          {:else}
            {#each info.reactions as rx (rx.senderJid + ':' + rx.emoji)}
              <div class="person-row">
                <Avatar jid={rx.senderJid} label={rx.displayName || rx.senderJid} size={34} />
                <div class="person-meta">
                  <div class="person-name">{rx.displayName || rx.senderJid}</div>
                  {#if (rx.timestamp ?? 0) > 0}
                    <div class="person-time">{formatReceiptTime(rx.timestamp)}</div>
                  {/if}
                </div>
                <span class="rx-emoji">{rx.emoji}</span>
              </div>
            {/each}
          {/if}
        </section>
      {/if}
    </div>
  </aside>
{/if}

<style>
  .info-drawer {
    width: 320px;
    flex-shrink: 0;
    border-left: 1px solid var(--border-subtle);
    background-color: var(--bg-panel);
    display: flex;
    flex-direction: column;
    min-height: 0;
  }

  .drawer-head {
    height: 54px;
    padding: 0 14px;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    border-bottom: 1px solid var(--border-subtle);
    flex-shrink: 0;
  }

  .drawer-head h3 {
    margin: 0;
    font-size: 15px;
    font-weight: 600;
    color: var(--text-primary);
  }

  .close-btn {
    width: 30px;
    height: 30px;
    border-radius: 50%;
    color: var(--text-secondary);
    display: flex;
    align-items: center;
    justify-content: center;
    font-size: 15px;
  }

  .close-btn:hover {
    background-color: var(--bg-hover);
    color: var(--text-primary);
  }

  .drawer-body {
    flex: 1;
    overflow-y: auto;
    padding: 14px;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }

  .preview-card {
    padding: 10px 12px;
    border-radius: var(--radius-md);
    background-color: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
  }

  .preview-text {
    font-size: 13px;
    color: var(--text-primary);
    white-space: pre-wrap;
    word-break: break-word;
    max-height: 110px;
    overflow-y: auto;
  }

  .preview-meta {
    margin-top: 6px;
    font-size: 11px;
    color: var(--text-muted);
    display: flex;
    gap: 4px;
  }

  .section {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .section-title {
    font-size: 12px;
    font-weight: 600;
    color: var(--accent-text);
    text-transform: uppercase;
    letter-spacing: 0.04em;
  }

  .person-row {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 4px 2px;
  }

  .person-meta {
    flex: 1;
    min-width: 0;
  }

  .person-name {
    font-size: 13.5px;
    color: var(--text-primary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .person-time {
    font-size: 11.5px;
    color: var(--text-muted);
  }

  .rx-emoji {
    font-size: 18px;
    flex-shrink: 0;
  }

  .status-note,
  .empty-note {
    margin: 0;
    font-size: 12.5px;
    color: var(--text-muted);
  }

  .status-err {
    margin: 0;
    font-size: 12.5px;
    color: var(--danger);
  }
</style>
