<script lang="ts">
  import { tick, untrack } from 'svelte'
  import type { store } from '../../../wailsjs/go/models'
  import { chatsStore } from '../stores/chats.svelte'
  import {
    dayKey,
    displayChatName,
    formatChatSubtitle,
    formatDateSeparator,
  } from '../utils/format'
  import Avatar from './Avatar.svelte'
  import ContactInfoDrawer from './ContactInfoDrawer.svelte'
  import CustomizeChatModal from './CustomizeChatModal.svelte'
  import ForwardModal from './ForwardModal.svelte'
  import GroupInfoDrawer from './GroupInfoDrawer.svelte'
  import MessageBubble from './MessageBubble.svelte'
  import AttachmentProgress from './AttachmentProgress.svelte'
  import MessageComposer from './MessageComposer.svelte'
  import MessageInfoDrawer from './MessageInfoDrawer.svelte'

  interface Props {
    onOpenSearch: () => void
  }

  let { onOpenSearch }: Props = $props()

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
  let stickToBottom = true
  let programmaticScroll = false
  let pendingScrollDelta = 0

  let dragDepth = 0
  let dragOver = $state(false)
  let lightbox = $state<{ url: string; caption: string } | null>(null)
  let groupInfoOpen = $state(false)
  let contactInfoOpen = $state(false)
  let messageInfoTarget = $state<store.Message | null>(null)
  let forwardTarget = $state<store.Message | null>(null)
  let headerMenuOpen = $state(false)
  let customizeChat = $state<store.Chat | null>(null)

  $effect(() => {
    void chatsStore.activeChatId
    untrack(() => {
      groupInfoOpen = false
      contactInfoOpen = false
      messageInfoTarget = null
    })
  })

  let activeChat = $derived(chatsStore.activeChat)
  let isGroup = $derived(activeChat?.isGroup ?? false)

  function isChatMuted(chat: store.Chat): boolean {
    return chat.muteUntil === -1 || chat.muteUntil > Math.floor(Date.now() / 1000)
  }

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
    if (m.deleted) {
      h += 20
      if (isGroup && !m.fromMe && !row.grouped) h += 18
      return h
    }
    if (m.type === 'image' || m.type === 'video') {
      if (m.media?.width && m.media?.height) {
        const scale = Math.min(1, 300 / m.media.width, 320 / m.media.height)
        h += Math.max(80, Math.round(m.media.height * scale)) + 8
      } else {
        h += 220
      }
      if (m.body) h += Math.max(1, Math.ceil(m.body.length / 44)) * 20
    } else if (m.type === 'sticker') {
      h += 140
    } else if (m.type === 'audio' || m.type === 'document') {
      h += 56
    } else {
      const lines = Math.max(1, Math.ceil((m.body?.length || 12) / 48))
      h += lines * 20
    }
    if (m.replyToId) {
      h += 46
      if (m.replyToPreview && /(?:https?:\/\/|www\.)/i.test(m.replyToPreview)) h += 140
    }
    if (m.body && /(?:https?:\/\/|www\.)/i.test(m.body)) h += 96
    if (isGroup && !m.fromMe && !row.grouped) h += 18
    if (m.reactions && m.reactions.length > 0 && !m.deleted) h += 26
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

  let outgoing = $derived(chatsStore.transfers.filter(t =>
    t.confirmed && t.chat === chatsStore.activeChatId &&
    !chatsStore.messages.some(message => message.id === t.messageId)
  ))

  let prevOutgoingCount = 0
  $effect(() => {
    const count = outgoing.length
    if (count > prevOutgoingCount || (count > 0 && stickToBottom)) {
      void tick().then(scrollToBottom)
    }
    prevOutgoingCount = count
  })

  function clearProgrammaticScrollSoon(): void {
    requestAnimationFrame(() => {
      requestAnimationFrame(() => {
        programmaticScroll = false
      })
    })
  }

  function scrollToBottom(): void {
    if (!scroller) return
    programmaticScroll = true
    const target = Math.max(0, scroller.scrollHeight - scroller.clientHeight)
    scroller.scrollTop = target
    scrollTop = scroller.scrollTop
    lastScrollTop = scrollTop
    clearProgrammaticScrollSoon()
  }

  function scheduleHeightFlush(): void {
    if (heightFlushPending) return
    heightFlushPending = true
    requestAnimationFrame(() => {
      heightFlushPending = false
      heightVersion++
      void tick().then(() => {
        if (!scroller) return
        if (stickToBottom) {
          pendingScrollDelta = 0
          scrollToBottom()
        } else if (pendingScrollDelta !== 0) {
          const delta = pendingScrollDelta
          pendingScrollDelta = 0
          programmaticScroll = true
          scroller.scrollTop = Math.max(0, scroller.scrollTop + delta)
          scrollTop = scroller.scrollTop
          lastScrollTop = scrollTop
          clearProgrammaticScrollSoon()
        }
      })
    })
  }

  function remeasureRow(key: string): void {
    const node = rowNodes.get(key)
    if (!node) return
    const h = Math.round(node.offsetHeight)
    if (h <= 0) return
    const prev = measuredHeights.get(key)
    if (prev !== undefined && Math.abs(prev - h) < 2) return

    if (!stickToBottom && scroller) {
      const idx = rows.findIndex((r) => r.key === key)
      if (idx !== -1 && layout.offsets[idx] < scroller.scrollTop) {
        const oldH = prev ?? estimateRowHeight(rows[idx])
        pendingScrollDelta += h - oldH
      }
    }

    measuredHeights.set(key, h)
    scheduleHeightFlush()
  }

  function remeasureAllMounted(): void {
    let anyChanged = false
    for (const [key, node] of rowNodes) {
      const h = Math.round(node.offsetHeight)
      if (h > 0) {
        measuredHeights.set(key, h)
        anyChanged = true
      }
    }
    if (anyChanged) {
      scheduleHeightFlush()
    }
  }

  // Measure each mounted row once (batched into a single rAF), remeasuring when content signature changes.
  function measureRow(node: HTMLElement, param: { key: string; sig: string }) {
    let currentKey = param.key
    let currentSig = param.sig
    rowNodes.set(currentKey, node)
    queueMicrotask(() => remeasureRow(currentKey))

    return {
      update(next: { key: string; sig: string }) {
        const keyChanged = next.key !== currentKey
        const sigChanged = next.sig !== currentSig
        if (keyChanged) {
          rowNodes.delete(currentKey)
          currentKey = next.key
          rowNodes.set(currentKey, node)
        }
        currentSig = next.sig
        if (keyChanged || sigChanged || !measuredHeights.has(currentKey)) {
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

  let voiceOpen = $state(false)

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
    if (!activeChat || voiceOpen) return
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
    try {
      const added = await chatsStore.loadOlderMessages()
      if (added > 0 && scroller) {
        await tick()
        const delta = layout.totalHeight - prevTotal
        programmaticScroll = true
        scroller.scrollTop = scroller.scrollTop + delta
        scrollTop = scroller.scrollTop
        lastScrollTop = scrollTop
        clearProgrammaticScrollSoon()
      }
    } finally {
      fetchingOlder = false
    }
  }

  function handleScroll(): void {
    if (!scroller || scrollRafPending || programmaticScroll) return
    scrollRafPending = true
    requestAnimationFrame(() => {
      scrollRafPending = false
      if (!scroller) return
      const nextTop = scroller.scrollTop
      const scrollingUp = nextTop < lastScrollTop
      lastScrollTop = nextTop
      scrollTop = nextTop

      if (!programmaticScroll) {
        const distFromBottom = scroller.scrollHeight - (nextTop + scroller.clientHeight)
        stickToBottom = distFromBottom < 48
      }

      if (
        !programmaticScroll &&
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

  // Single ResizeObserver for the viewport container only (updates height & remeasures mounted rows on width change)
  $effect(() => {
    const el = scroller
    if (!el) return
    let lastWidth = el.clientWidth
    viewportHeight = el.clientHeight || 600
    const ro = new ResizeObserver(() => {
      const w = el.clientWidth
      const h = el.clientHeight || 600
      const widthChanged = Math.abs(w - lastWidth) >= 2
      const heightChanged = h !== viewportHeight

      if (heightChanged) viewportHeight = h

      if (widthChanged) {
        lastWidth = w
        measuredHeights.clear()
        pendingScrollDelta = 0
        requestAnimationFrame(() => {
          remeasureAllMounted()
        })
      } else if (heightChanged && stickToBottom) {
        requestAnimationFrame(() => {
          scrollToBottom()
        })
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
      groupInfoOpen = false
      headerMenuOpen = false
      readyForOlder = false
      stickToBottom = true
      pendingScrollDelta = 0
      measuredHeights.clear()
      heightVersion += 1
      void tick().then(() => {
        requestAnimationFrame(() => {
          if (!scroller) return
          scrollToBottom()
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
      if (stickToBottom || distFromBottom < 140) {
        stickToBottom = true
        void tick().then(() => {
          scrollToBottom()
        })
      }
    })
  })

  // Remeasure a message row whenever its reactions change so pills never overlap the next bubble
  $effect(() => {
    const seq = chatsStore.reactionSeq
    if (seq === 0) return
    untrack(() => {
      const msgId = chatsStore.lastReactedMsgId
      if (!msgId) return
      const key = `msg:${msgId}`
      void tick().then(() => {
        requestAnimationFrame(() => {
          remeasureRow(key)
        })
      })
    })
  })
</script>

<svelte:window
  onclick={() => {
    if (headerMenuOpen) headerMenuOpen = false
  }}
  onkeydown={(e) => {
    if (lightbox && e.key === 'Escape') {
      e.preventDefault()
      e.stopImmediatePropagation()
      lightbox = null
    }
  }}
/>

<div class="conversation-shell">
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
    {@const subtitle = formatChatSubtitle(activeChat)}
    <header class="chat-header">
      <div class="header-main">
        <Avatar
          jid={activeChat.id}
          label={title}
          size={36}
          onPreview={(url, caption) => (lightbox = { url, caption })}
        />
        <button
          type="button"
          class="header-meta-btn"
          onclick={() => {
            messageInfoTarget = null
            if (activeChat.isGroup) {
              contactInfoOpen = false
              groupInfoOpen = !groupInfoOpen
            } else {
              groupInfoOpen = false
              contactInfoOpen = !contactInfoOpen
            }
          }}
          title={activeChat.isGroup ? 'Group info' : 'Contact info'}
        >
          <div class="header-title">{title}</div>
          {#if chatsStore.activeTypingLabel}
            <div class="header-sub typing">{chatsStore.activeTypingLabel}</div>
          {:else if activeChat.isGroup && subtitle}
            <div class="header-sub">{subtitle}</div>
          {/if}
        </button>
      </div>
      <div class="header-actions">
        <button
          type="button"
          class="hdr-btn"
          title="Search messages (Ctrl+Shift+F)"
          aria-label="Search messages"
          onclick={onOpenSearch}
        >
          🔍
        </button>
        {#if activeChat.isGroup}
          <button
            type="button"
            class="hdr-btn"
            class:active={groupInfoOpen}
            title="Group info & participants"
            aria-label="Group info"
            onclick={() => {
              messageInfoTarget = null
              groupInfoOpen = !groupInfoOpen
            }}
          >
            ℹ
          </button>
        {/if}
        <div class="hdr-menu-wrap">
          <button
            type="button"
            class="hdr-btn"
            class:active={headerMenuOpen}
            title="Chat actions (Pin, Mute, Archive)"
            aria-label="Chat actions"
            onclick={(e) => {
              e.stopPropagation()
              headerMenuOpen = !headerMenuOpen
            }}
          >
            ⋮
          </button>
          {#if headerMenuOpen}
            <div
              class="hdr-menu"
              role="menu"
              tabindex="-1"
              onclick={(e) => e.stopPropagation()}
              onkeydown={(e) => {
                if (e.key === 'Escape') headerMenuOpen = false
              }}
            >
              <button
                type="button"
                role="menuitem"
                onclick={(e) => {
                  e.stopPropagation()
                  headerMenuOpen = false
                  void chatsStore.togglePin(activeChat)
                }}
              >
                {activeChat.pinned > 0 ? 'Unpin chat' : 'Pin chat'}
              </button>
              {#if isChatMuted(activeChat)}
                <button
                  type="button"
                  role="menuitem"
                  onclick={(e) => {
                    e.stopPropagation()
                    headerMenuOpen = false
                    void chatsStore.setMute(activeChat, false, 0)
                  }}
                >
                  Unmute notifications
                </button>
              {:else}
                <button
                  type="button"
                  role="menuitem"
                  onclick={(e) => {
                    e.stopPropagation()
                    headerMenuOpen = false
                    void chatsStore.setMute(activeChat, true, 8 * 3600)
                  }}
                >
                  Mute for 8 hours
                </button>
                <button
                  type="button"
                  role="menuitem"
                  onclick={(e) => {
                    e.stopPropagation()
                    headerMenuOpen = false
                    void chatsStore.setMute(activeChat, true, 7 * 24 * 3600)
                  }}
                >
                  Mute for 1 week
                </button>
                <button
                  type="button"
                  role="menuitem"
                  onclick={(e) => {
                    e.stopPropagation()
                    headerMenuOpen = false
                    void chatsStore.setMute(activeChat, true, 0)
                  }}
                >
                  Mute always
                </button>
              {/if}
              <button
                type="button"
                role="menuitem"
                onclick={(e) => {
                  e.stopPropagation()
                  headerMenuOpen = false
                  void chatsStore.toggleArchive(activeChat)
                }}
              >
                {activeChat.archived ? 'Unarchive chat' : 'Archive chat'}
              </button>
              <div class="hdr-menu-sep"></div>
              <button
                type="button"
                role="menuitem"
                onclick={(e) => {
                  e.stopPropagation()
                  headerMenuOpen = false
                  customizeChat = activeChat
                }}
              >
                Customize appearance…
              </button>
              <button
                type="button"
                role="menuitem"
                onclick={(e) => {
                  e.stopPropagation()
                  headerMenuOpen = false
                  void chatsStore.hideChat(activeChat)
                }}
              >
                Hide from sidebar
              </button>
            </div>
          {/if}
        </div>
      </div>
    </header>

    <div class="msg-scroller" bind:this={scroller} onscroll={handleScroll}>
      {#if chatsStore.loadingOlder}
        <div class="older-indicator">Loading older messages…</div>
      {/if}

      {#if chatsStore.loadingChat && rows.length === 0}
        <div class="empty-messages">Loading messages…</div>
      {:else if rows.length === 0 && !outgoing.length}
        <div class="empty-messages">No messages cached in this chat yet.</div>
      {:else}
        <div class="virtual-canvas" style:height="{layout.totalHeight}px">
          {#each visibleRows as row, i (row.key)}
            {@const idx = visibleRange.start + i}
            {@const sig = row.kind === 'msg' ? `${row.message.edited ? 1 : 0}:${row.message.deleted ? 1 : 0}:${row.message.body?.length ?? 0}:${row.message.media?.status ?? ''}` : ''}
            <div
              class="virtual-row"
              style:transform="translateY({layout.offsets[idx]}px)"
              use:measureRow={{ key: row.key, sig }}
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
                  selfJID={chatsStore.selfJID}
                  selfIDs={chatsStore.selfIDs}
                  onReply={(m) => chatsStore.setReplyTo(m)}
                  onReact={(m, emoji) => void chatsStore.reactToMessage(m, emoji)}
                  onDelete={(m, forEveryone) => void chatsStore.deleteMessage(m, forEveryone)}
                  onForward={(m) => (forwardTarget = m)}
                  onInfo={(m) => {
                    groupInfoOpen = false
                    contactInfoOpen = false
                    messageInfoTarget = m
                  }}
                  onOpenLightbox={(url, caption) => (lightbox = { url, caption })}
                  onMediaLoaded={() => remeasureRow(row.key)}
                />
              {/if}
            </div>
          {/each}
        </div>
      {/if}
      {#each outgoing as transfer (transfer.id)}
        <div class="outgoing-transfer">
          <strong>{transfer.file.name}</strong>
          {#if transfer.caption}<span>{transfer.caption}</span>{/if}
          <AttachmentProgress {transfer} />
          {#if transfer.phase === 'failed'}
            <button onclick={() => chatsStore.discardTransfer(transfer)}>Dismiss</button>
          {/if}
        </div>
      {/each}
    </div>

    <MessageComposer bind:voiceOpen />

    {#if dragOver && !voiceOpen}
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

{#if groupInfoOpen && activeChat?.isGroup}
  <GroupInfoDrawer
    chatId={activeChat.id}
    chatName={displayChatName(activeChat.name, activeChat.id)}
    onClose={() => (groupInfoOpen = false)}
    onPreviewAvatar={(url, caption) => (lightbox = { url, caption })}
  />
{:else if contactInfoOpen && activeChat && !activeChat.isGroup}
  <ContactInfoDrawer
    chat={activeChat}
    onClose={() => (contactInfoOpen = false)}
    onOpenSearch={onOpenSearch}
    onOpenCustomize={() => (customizeChat = activeChat)}
    onPreviewLightbox={(url, caption) => (lightbox = { url, caption })}
  />
{:else if messageInfoTarget}
  <MessageInfoDrawer
    message={messageInfoTarget}
    onClose={() => (messageInfoTarget = null)}
  />
{/if}
</div>

<ForwardModal message={forwardTarget} onClose={() => (forwardTarget = null)} />
<CustomizeChatModal chat={customizeChat} onClose={() => (customizeChat = null)} />

<style>
  .conversation-shell {
    flex: 1;
    min-width: 0;
    height: 100%;
    display: flex;
  }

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
    padding: 0 16px;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    background-color: var(--bg-panel);
    border-bottom: 1px solid var(--border-subtle);
    flex-shrink: 0;
  }

  .header-main {
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
    flex: 1;
  }

  .header-meta-btn {
    min-width: 0;
    flex: 1;
    text-align: left;
    padding: 4px 6px;
    margin-left: -6px;
    border-radius: 6px;
    cursor: pointer;
    transition: background-color 100ms ease;
  }

  .header-meta-btn:hover {
    background-color: var(--bg-hover);
  }

  .header-actions {
    display: flex;
    align-items: center;
    gap: 4px;
    flex-shrink: 0;
  }

  .hdr-btn {
    width: 32px;
    height: 32px;
    border-radius: 6px;
    display: flex;
    align-items: center;
    justify-content: center;
    font-size: 14px;
    color: var(--text-secondary);
    transition: background-color 100ms ease, color 100ms ease;
  }

  .hdr-btn:hover,
  .hdr-btn.active {
    background-color: var(--bg-hover);
    color: var(--text-primary);
  }

  .hdr-menu-wrap {
    position: relative;
  }

  .hdr-menu {
    position: absolute;
    top: 38px;
    right: 0;
    min-width: 176px;
    padding: 4px;
    border-radius: 8px;
    background: var(--bg-panel);
    border: 1px solid var(--border-strong);
    box-shadow: 0 10px 30px rgba(0, 0, 0, 0.45);
    display: flex;
    flex-direction: column;
    z-index: 60;
  }

  .hdr-menu button {
    text-align: left;
    padding: 7px 10px;
    border-radius: 5px;
    font-size: 12.5px;
    color: var(--text-primary);
  }

  .hdr-menu button:hover {
    background: var(--bg-hover);
  }

  .hdr-menu-sep {
    height: 1px;
    background: var(--border-subtle);
    margin: 4px 6px;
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

  .outgoing-transfer {
    display: grid; gap: 6px; margin: 8px 16px 8px auto; padding: 12px;
    width: min(320px, 80%); border-radius: var(--radius-md);
    background: var(--bg-elevated); color: var(--text-primary); overflow-wrap: anywhere;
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
    border-radius: var(--radius-md);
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
