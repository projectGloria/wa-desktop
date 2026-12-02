<script lang="ts">
  import { tick, untrack } from 'svelte'
  import type { store } from '../../../wailsjs/go/models'
  import { chatsStore } from '../stores/chats.svelte'
  import {
    dayKey,
    displayChatName,
    formatDateSeparator,
    formatJidLabel,
  } from '../utils/format'
  import Avatar from './Avatar.svelte'
  import MessageBubble from './MessageBubble.svelte'
  import MessageComposer from './MessageComposer.svelte'

  type VirtualRow =
    | { kind: 'date'; key: string; label: string }
    | { kind: 'msg'; key: string; message: store.Message; grouped: boolean }

  const OVERSCAN = 8
  const GROUP_WINDOW_SEC = 300

  let scroller = $state<HTMLDivElement | null>(null)
  let scrollTop = $state(0)
  let viewportHeight = $state(600)
  let heightVersion = $state(0)

  const measuredHeights = new Map<string, number>()
  const rowNodes = new Map<string, HTMLElement>()
  let heightFlushPending = false
  let scrollRafPending = false
  let lastScrollTop = 0
  let readyForOlder = false
  let fetchingOlder = false
  let lastOlderFetchAt = 0

  let dragDepth = 0
  let dragOver = $state(false)
  let lightbox = $state<{ url: string; caption: string } | null>(null)

  let activeChat = $derived(chatsStore.activeChat)
  let isGroup = $derived(activeChat?.isGroup ?? false)

  let rows = $derived.by<VirtualRow[]>(() => {
    const msgs = chatsStore.messages
    const out: VirtualRow[] = []
    let prevDay = ''
    let prevMsg: store.Message | null = null

    for (const m of msgs) {
      const dk = dayKey(m.timestamp)
      if (dk !== prevDay) {
        out.push({
          kind: 'date',
          key: `date:${dk}`,
          label: formatDateSeparator(m.timestamp),
        })
        prevDay = dk
        prevMsg = null
      }

      const grouped =
        prevMsg !== null &&
        prevMsg.fromMe === m.fromMe &&
        prevMsg.senderJid === m.senderJid &&
        m.timestamp - prevMsg.timestamp <= GROUP_WINDOW_SEC

      out.push({ kind: 'msg', key: `msg:${m.id}`, message: m, grouped })
      prevMsg = m
    }
    return out
  })

  function estimateRowHeight(row: VirtualRow): number {
    if (row.kind === 'date') return 38
    const m = row.message
    let h = 36
    if (m.type === 'image' || m.type === 'video') {
      h += 176
      if (m.body) h += Math.max(1, Math.ceil(m.body.length / 44)) * 20
    } else if (m.type === 'sticker') {
      h += 140
    } else if (m.type === 'audio' || m.type === 'document') {
      h += 56
    } else {
      const lines = Math.max(1, Math.ceil((m.body?.length || 12) / 48))
      h += lines * 20
    }
    if (m.replyToId) h += 46
    if (isGroup && !m.fromMe && !row.grouped) h += 18
    return h
  }

  let layout = $derived.by(() => {
    void heightVersion
    const offsets = new Float64Array(rows.length + 1)
    let y = 12
    for (let i = 0; i < rows.length; i++) {
      offsets[i] = y
      y += measuredHeights.get(rows[i].key) ?? estimateRowHeight(rows[i])
    }
    offsets[rows.length] = y + 12
    return { offsets, totalHeight: offsets[rows.length] }
  })

  function findStartIndex(offsets: Float64Array, targetY: number): number {
    let lo = 0
    let hi = rows.length
    while (lo < hi) {
      const mid = (lo + hi) >>> 1
      if (offsets[mid + 1] <= targetY) {
        lo = mid + 1
      } else {
        hi = mid
      }
    }
    return lo
  }

  let visibleRange = $derived.by(() => {
    if (rows.length === 0) return { start: 0, end: 0 }
    const start = Math.max(0, findStartIndex(layout.offsets, scrollTop) - OVERSCAN)
    const end = Math.min(
      rows.length,
      findStartIndex(layout.offsets, scrollTop + viewportHeight) + OVERSCAN + 1,
    )
    return { start, end }
  })

  let visibleRows = $derived(rows.slice(visibleRange.start, visibleRange.end))

  function scheduleHeightFlush(): void {
    if (heightFlushPending) return
    heightFlushPending = true
    requestAnimationFrame(() => {
      heightFlushPending = false
      heightVersion++
    })
  }

  function remeasureRow(key: string): void {
    const node = rowNodes.get(key)
    if (!node) return
    const h = Math.round(node.offsetHeight)
    if (h <= 0) return
    const prev = measuredHeights.get(key)
    if (prev !== undefined && Math.abs(prev - h) < 2) return
    measuredHeights.set(key, h)
    scheduleHeightFlush()
  }

  // Measure each mounted row once (batched into a single rAF), never looping via per-row ResizeObservers.
  function measureRow(node: HTMLElement, key: string) {
    let currentKey = key
    rowNodes.set(currentKey, node)
    queueMicrotask(() => remeasureRow(currentKey))

    return {
      update(nextKey: string) {
        if (nextKey !== currentKey) {
          rowNodes.delete(currentKey)
          currentKey = nextKey
          rowNodes.set(currentKey, node)
        }
        if (!measuredHeights.has(currentKey)) {
          queueMicrotask(() => remeasureRow(currentKey))
        }
      },
      destroy() {
        if (rowNodes.get(currentKey) === node) {
          rowNodes.delete(currentKey)
        }
      },
    }
  }

  function handleDragEnter(e: DragEvent): void {
    if (!activeChat || !e.dataTransfer?.types.includes('Files')) return
    e.preventDefault()
    dragDepth++
    dragOver = true
  }

  function handleDragOver(e: DragEvent): void {
    if (!activeChat || !e.dataTransfer?.types.includes('Files')) return
    e.preventDefault()
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy'
  }

  function handleDragLeave(e: DragEvent): void {
    if (!activeChat) return
    e.preventDefault()
    dragDepth = Math.max(0, dragDepth - 1)
    if (dragDepth === 0) dragOver = false
  }

  function handleDrop(e: DragEvent): void {
    e.preventDefault()
    dragDepth = 0
    dragOver = false
    if (!activeChat) return
    const file = e.dataTransfer?.files?.[0]
    if (file) {
      chatsStore.setPendingFile(file)
    }
  }

  async function triggerLoadOlder(): Promise<void> {
    if (fetchingOlder || !scroller || !chatsStore.hasMoreMessages) return
    const now = Date.now()
    if (now - lastOlderFetchAt < 300) return

    fetchingOlder = true
    lastOlderFetchAt = now
    const prevTotal = layout.totalHeight
    const prevTop = scroller.scrollTop
    try {
      const added = await chatsStore.loadOlderMessages()
      if (added > 0 && scroller) {
        await tick()
        const delta = layout.totalHeight - prevTotal
        scroller.scrollTop = prevTop + delta
        scrollTop = scroller.scrollTop
        lastScrollTop = scrollTop
      }
    } finally {
      fetchingOlder = false
    }
  }

  function handleScroll(): void {
    if (!scroller || scrollRafPending) return
    scrollRafPending = true
    requestAnimationFrame(() => {
      scrollRafPending = false
      if (!scroller) return
      const nextTop = scroller.scrollTop
      const scrollingUp = nextTop < lastScrollTop
      lastScrollTop = nextTop
      scrollTop = nextTop

      if (
        readyForOlder &&
        scrollingUp &&
        nextTop < 160 &&
        chatsStore.hasMoreMessages &&
        !chatsStore.loadingOlder
      ) {
        void triggerLoadOlder()
      }
    })
  }

  // Single ResizeObserver for the viewport container only (updates height & invalidates row heights on width change)
  $effect(() => {
    const el = scroller
    if (!el) return
    let lastWidth = el.clientWidth
    viewportHeight = el.clientHeight || 600
    const ro = new ResizeObserver(() => {
      const w = el.clientWidth
      const h = el.clientHeight || 600
      if (h !== viewportHeight) viewportHeight = h
      if (Math.abs(w - lastWidth) >= 4) {
        lastWidth = w
        measuredHeights.clear()
        scheduleHeightFlush()
      }
    })
    ro.observe(el)
    return () => ro.disconnect()
  })

  // Jump to bottom on chat switch and arm upward pagination only after landing at bottom
  $effect(() => {
    const seq = chatsStore.chatSwitchSeq
    if (seq === 0) return
    untrack(() => {
      readyForOlder = false
      measuredHeights.clear()
      heightVersion += 1
      void tick().then(() => {
        requestAnimationFrame(() => {
          if (!scroller) return
          scroller.scrollTop = scroller.scrollHeight
          scrollTop = scroller.scrollTop
          lastScrollTop = scrollTop
          readyForOlder = true
        })
      })
    })
  })

  // Stick to bottom on new incoming message when already near bottom
  $effect(() => {
    const seq = chatsStore.liveMessageSeq
    if (seq === 0) return
    untrack(() => {
      const el = scroller
      if (!el) return
      const distFromBottom = el.scrollHeight - (el.scrollTop + el.clientHeight)
      if (distFromBottom < 140) {
        void tick().then(() => {
          if (!scroller) return
          scroller.scrollTop = scroller.scrollHeight
          scrollTop = scroller.scrollTop
          lastScrollTop = scrollTop
        })
      }
    })
  })
</script>

<section
  class="message-pane"
  ondragenter={handleDragEnter}
  ondragover={handleDragOver}
  ondragleave={handleDragLeave}
  ondrop={handleDrop}
  aria-label="Conversation"
>
  {#if !activeChat}
    <div class="empty-pane">
      <h2>wa-desktop</h2>
      <p>Select a chat from the sidebar or press <kbd>Ctrl+K</kbd> to jump to one.</p>
    </div>
  {:else}
    {@const title = displayChatName(activeChat.name, activeChat.id)}
    <header class="chat-header">
      <Avatar jid={activeChat.id} label={title} size={36} />
      <div class="header-meta">
        <div class="header-title">{title}</div>
        {#if chatsStore.activeTypingLabel}
          <div class="header-sub typing">{chatsStore.activeTypingLabel}</div>
        {:else}
          <div class="header-sub">
            {activeChat.isGroup ? 'Group chat' : formatJidLabel(activeChat.id)}
          </div>
        {/if}
      </div>
    </header>

    <div class="msg-scroller" bind:this={scroller} onscroll={handleScroll}>
      {#if chatsStore.loadingOlder}
        <div class="older-indicator">Loading older messages…</div>
      {/if}

      {#if chatsStore.loadingChat && rows.length === 0}
        <div class="empty-messages">Loading messages…</div>
      {:else if rows.length === 0}
        <div class="empty-messages">No messages cached in this chat yet.</div>
      {:else}
        <div class="virtual-canvas" style:height="{layout.totalHeight}px">
          {#each visibleRows as row, i (row.key)}
            {@const idx = visibleRange.start + i}
            <div
              class="virtual-row"
              style:transform="translateY({layout.offsets[idx]}px)"
              use:measureRow={row.key}
            >
              {#if row.kind === 'date'}
                <div class="date-sep">
                  <span>{row.label}</span>
                </div>
              {:else}
                <MessageBubble
                  message={row.message}
                  {isGroup}
                  grouped={row.grouped}
                  onReply={(m) => chatsStore.setReplyTo(m)}
                  onOpenLightbox={(url, caption) => (lightbox = { url, caption })}
                  onMediaLoaded={() => remeasureRow(row.key)}
                />
              {/if}
            </div>
          {/each}
        </div>
      {/if}
    </div>

    <MessageComposer />

    {#if dragOver}
      <div class="drop-overlay">
        <div class="drop-card">Drop image or file to attach</div>
      </div>
    {/if}
  {/if}

  {#if lightbox}
    <div
      class="lightbox"
      role="dialog"
      aria-modal="true"
      aria-label="Full-size preview"
      tabindex="-1"
      onclick={(e) => {
        if (e.target === e.currentTarget) lightbox = null
      }}
      onkeydown={(e) => {
        if (e.key === 'Escape') lightbox = null
      }}
    >
      <button type="button" class="lightbox-close" aria-label="Close preview" onclick={() => (lightbox = null)}>
        ×
      </button>
      <img src={lightbox.url} alt={lightbox.caption || 'Full-size attachment'} />
      {#if lightbox.caption}
        <div class="lightbox-caption">{lightbox.caption}</div>
      {/if}
    </div>
  {/if}
</section>

<style>
  .message-pane {
    position: relative;
    flex: 1;
    min-width: 0;
    height: 100%;
    display: flex;
    flex-direction: column;
    background-color: var(--bg-app);
  }

  .empty-pane {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 8px;
    color: var(--text-secondary);
    text-align: center;
    padding: 24px;
  }

  .empty-pane h2 {
    margin: 0;
    font-size: 20px;
    font-weight: 600;
    color: var(--text-primary);
  }

  .empty-pane p {
    margin: 0;
    font-size: 13.5px;
  }

  .empty-pane kbd {
    font-family: var(--font-mono);
    font-size: 12px;
    padding: 1px 6px;
    border-radius: var(--radius-sm);
    background-color: var(--bg-elevated);
    border: 1px solid var(--border-strong);
    color: var(--text-primary);
  }

  .chat-header {
    height: 54px;
    padding: 0 18px;
    display: flex;
    align-items: center;
    gap: 12px;
    background-color: var(--bg-panel);
    border-bottom: 1px solid var(--border-subtle);
    flex-shrink: 0;
  }

  .header-meta {
    min-width: 0;
    display: flex;
    flex-direction: column;
  }

  .header-title {
    font-size: 14.5px;
    font-weight: 600;
    color: var(--text-primary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .header-sub {
    font-size: 12px;
    color: var(--text-secondary);
  }

  .header-sub.typing {
    color: var(--accent);
    font-weight: 500;
  }

  .msg-scroller {
    flex: 1;
    overflow-y: auto;
    overflow-x: hidden;
    position: relative;
  }

  .older-indicator {
    position: sticky;
    top: 8px;
    z-index: 2;
    width: fit-content;
    margin: 0 auto;
    padding: 4px 12px;
    border-radius: 999px;
    background-color: var(--bg-elevated);
    border: 1px solid var(--border-strong);
    color: var(--text-secondary);
    font-size: 12px;
  }

  .empty-messages {
    padding: 40px 20px;
    text-align: center;
    color: var(--text-muted);
    font-size: 13px;
  }

  .virtual-canvas {
    position: relative;
    width: 100%;
  }

  .virtual-row {
    position: absolute;
    top: 0;
    left: 0;
    width: 100%;
  }

  .date-sep {
    display: flex;
    justify-content: center;
    padding: 10px 0 6px;
  }

  .date-sep span {
    padding: 4px 12px;
    border-radius: 999px;
    background-color: var(--bg-panel);
    border: 1px solid var(--border-subtle);
    color: var(--text-secondary);
    font-size: 11.5px;
    font-weight: 500;
  }

  .drop-overlay {
    position: absolute;
    inset: 0;
    z-index: 20;
    background-color: rgba(11, 20, 26, 0.78);
    display: flex;
    align-items: center;
    justify-content: center;
    pointer-events: none;
  }

  .drop-card {
    padding: 20px 28px;
    border-radius: var(--radius-lg);
    border: 2px dashed var(--accent);
    background-color: var(--bg-panel);
    color: var(--text-primary);
    font-size: 15px;
    font-weight: 600;
  }

  .lightbox {
    position: fixed;
    inset: 0;
    z-index: 100;
    background-color: rgba(0, 0, 0, 0.88);
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 12px;
    padding: 36px;
  }

  .lightbox img {
    max-width: 92vw;
    max-height: 82vh;
    border-radius: 6px;
    object-fit: contain;
  }

  .lightbox-caption {
    color: var(--text-primary);
    font-size: 14px;
    max-width: 70vw;
    text-align: center;
  }

  .lightbox-close {
    position: fixed;
    top: 44px;
    right: 20px;
    width: 34px;
    height: 34px;
    border-radius: 50%;
    background-color: rgba(255, 255, 255, 0.14);
    color: #fff;
    font-size: 22px;
    line-height: 1;
  }
</style>
