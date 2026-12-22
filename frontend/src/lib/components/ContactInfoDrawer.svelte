<script lang="ts">
  import { untrack } from 'svelte'
  import type { store, wa } from '../../../wailsjs/go/models'
  import {
    avatarUrl,
    getContactInfo,
    listChatMedia,
    mediaFileUrl,
    mediaThumbUrl,
    openExternalURL,
  } from '../api/wa'
  import { chatsStore } from '../stores/chats.svelte'
  import { displayChatName, formatChatTimestamp } from '../utils/format'
  import Avatar from './Avatar.svelte'
  import Icon from './Icon.svelte'

  interface Props {
    chat: store.Chat | null
    onClose: () => void
    onOpenSearch: () => void
    onOpenCustomize: () => void
    onPreviewLightbox: (url: string, caption: string) => void
  }

  let { chat, onClose, onOpenSearch, onOpenCustomize, onPreviewLightbox }: Props = $props()

  let info = $state<wa.ContactInfo | null>(null)
  let loading = $state(false)
  let activeTab = $state<'media' | 'docs' | 'links'>('media')
  let tabItems = $state<store.Message[]>([])
  let tabLoading = $state(false)
  let infoSeq = 0
  let tabSeq = 0

  $effect(() => {
    const chatId = chat?.id ?? null
    if (!chatId) {
      info = null
      tabItems = []
      return
    }
    const seq = ++infoSeq
    untrack(() => {
      loading = true
      activeTab = 'media'
      void (async () => {
        try {
          const res = await getContactInfo(chatId)
          if (seq === infoSeq && chat?.id === chatId) info = res
        } catch {
          if (seq === infoSeq) info = null
        } finally {
          if (seq === infoSeq) loading = false
        }
      })()
      void loadTab(chatId, 'media')
    })
  })

  async function loadTab(chatId: string, kind: 'media' | 'docs' | 'links'): Promise<void> {
    activeTab = kind
    const seq = ++tabSeq
    tabLoading = true
    try {
      const items = await listChatMedia(chatId, kind, 60)
      if (seq === tabSeq && chat?.id === chatId) tabItems = items ?? []
    } catch {
      if (seq === tabSeq) tabItems = []
    } finally {
      if (seq === tabSeq) tabLoading = false
    }
  }

  function extractFirstLink(body: string): string {
    const m = body.match(/(?:https?:\/\/|www\.)[^\s<>"'\)\]]+/i)
    return m ? m[0].replace(/[.,;:!?]+$/, '') : ''
  }

  let displayName = $derived(
    chat ? displayChatName(info?.displayName || chat.name, chat.id) : '',
  )
  let avatarVersion = $derived(chat ? (chatsStore.avatarVersions[chat.id] ?? 0) : 0)
  let isMuted = $derived(
    chat ? chat.muteUntil === -1 || chat.muteUntil > Math.floor(Date.now() / 1000) : false,
  )
</script>

<svelte:window
  onkeydown={(e) => {
    if (!e.defaultPrevented && chat && e.key === 'Escape') {
      e.preventDefault()
      onClose()
    }
  }}
/>

{#if chat}
  <aside class="contact-drawer" aria-label="Contact info">
    <header class="drawer-head">
      <h3>Contact info</h3>
      <button type="button" class="close-btn" aria-label="Close contact info" onclick={onClose}>✕</button>
    </header>

    <div class="drawer-body">
      <section class="hero">
        <Avatar
          jid={chat.id}
          label={displayName}
          size={112}
          onPreview={() => onPreviewLightbox(avatarUrl(chat.id, avatarVersion, true), displayName)}
        />
        <h2 class="hero-name">{displayName}</h2>
        {#if info?.phone}
          <div class="hero-phone">{info.phone}</div>
        {/if}
        {#if info?.pushName && info.pushName !== displayName}
          <div class="hero-push">~{info.pushName}</div>
        {/if}
        {#if info?.verifiedName}
          <div class="hero-verified">✓ {info.verifiedName}</div>
        {/if}

        <div class="quick-actions">
          <button
            type="button"
            class="qa-btn"
            onclick={() => {
              onClose()
              onOpenSearch()
            }}
          >
            <Icon name="search" />
            <span>Search</span>
          </button>
          <button
            type="button"
            class="qa-btn"
            onclick={() => void chatsStore.setMute(chat, !isMuted, 0)}
          >
            <Icon name={isMuted ? 'bell' : 'muted'} />
            <span>{isMuted ? 'Unmute' : 'Mute'}</span>
          </button>
          <button type="button" class="qa-btn" onclick={onOpenCustomize}>
            <Icon name="edit" />
            <span>Customize</span>
          </button>
        </div>
      </section>

      <section class="card">
        <div class="card-label">About</div>
        <div class="card-value">
          {#if loading && !info}
            Loading…
          {:else if info?.about}
            {info.about}
          {:else}
            <span class="muted">No About text</span>
          {/if}
        </div>
      </section>

      <section class="card">
        <div class="card-label">Media, links and docs</div>
        <div class="tabs">
          <button
            type="button"
            class:active={activeTab === 'media'}
            onclick={() => void loadTab(chat.id, 'media')}
          >
            Media
          </button>
          <button
            type="button"
            class:active={activeTab === 'docs'}
            onclick={() => void loadTab(chat.id, 'docs')}
          >
            Docs
          </button>
          <button
            type="button"
            class:active={activeTab === 'links'}
            onclick={() => void loadTab(chat.id, 'links')}
          >
            Links
          </button>
        </div>

        {#if tabLoading}
          <p class="muted small">Loading…</p>
        {:else if tabItems.length === 0}
          <p class="muted small">None cached in this chat yet</p>
        {:else if activeTab === 'media'}
          <div class="media-grid">
            {#each tabItems as item (item.id)}
              {@const isVideo = item.type === 'video'}
              {@const thumb = item.media?.hasThumb
                ? mediaThumbUrl(item.chatId, item.id)
                : isVideo
                  ? ''
                  : mediaFileUrl(item.chatId, item.id, true)}
              <button
                type="button"
                class="media-tile"
                onclick={() => {
                  if (isVideo) {
                    void chatsStore.openMedia(item.chatId, item.id)
                  } else {
                    onPreviewLightbox(mediaFileUrl(item.chatId, item.id, true), item.body || '')
                  }
                }}
              >
                {#if thumb}
                  <img src={thumb} alt={item.body || item.type} loading="lazy" />
                {:else}
                  <span class="video-tile-placeholder">▶ Video</span>
                {/if}
              </button>
            {/each}
          </div>
        {:else if activeTab === 'docs'}
          <div class="item-list">
            {#each tabItems as item (item.id)}
              <button
                type="button"
                class="list-row"
                onclick={() => void chatsStore.openMedia(item.chatId, item.id)}
              >
                <span class="list-title">{item.media?.fileName || item.body || 'Document'}</span>
                <span class="list-sub">{formatChatTimestamp(item.timestamp)}</span>
              </button>
            {/each}
          </div>
        {:else}
          <div class="item-list">
            {#each tabItems as item (item.id)}
              {@const href = extractFirstLink(item.body || '')}
              {#if href}
                <button
                  type="button"
                  class="list-row"
                  onclick={() => void openExternalURL(href)}
                >
                  <span class="list-title link">{href}</span>
                  <span class="list-sub">{formatChatTimestamp(item.timestamp)}</span>
                </button>
              {/if}
            {/each}
          </div>
        {/if}
      </section>

      {#if info && info.commonGroups.length > 0}
        <section class="card">
          <div class="card-label">{info.commonGroups.length} {info.commonGroups.length === 1 ? 'group' : 'groups'} in common</div>
          <div class="item-list">
            {#each info.commonGroups as grp (grp.id)}
              <button
                type="button"
                class="group-row"
                onclick={() => {
                  onClose()
                  void chatsStore.selectChat(grp.id)
                }}
              >
                <Avatar jid={grp.id} label={displayChatName(grp.name, grp.id)} size={34} />
                <span class="group-name">{displayChatName(grp.name, grp.id)}</span>
              </button>
            {/each}
          </div>
        </section>
      {/if}

      <section class="card actions-card">
        <button type="button" class="action-row" onclick={() => void chatsStore.togglePin(chat)}>
          {chat.pinned > 0 ? 'Unpin chat' : 'Pin chat'}
        </button>
        <button type="button" class="action-row" onclick={() => void chatsStore.toggleArchive(chat)}>
          {chat.archived ? 'Unarchive chat' : 'Archive chat'}
        </button>
        <button
          type="button"
          class="action-row danger"
          onclick={() => {
            onClose()
            void chatsStore.hideChat(chat)
          }}
        >
          Hide chat from sidebar
        </button>
      </section>
    </div>
  </aside>
{/if}

<style>
  .contact-drawer {
    width: 340px;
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
    padding: 16px 14px;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }

  .hero {
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    gap: 4px;
    padding-bottom: 6px;
  }

  .hero-name {
    margin: 8px 0 0;
    font-size: 18px;
    font-weight: 600;
    color: var(--text-primary);
  }

  .hero-phone {
    font-size: 13.5px;
    color: var(--text-secondary);
  }

  .hero-push {
    font-size: 12.5px;
    color: var(--text-muted);
  }

  .hero-verified {
    font-size: 12px;
    color: var(--accent-text);
    font-weight: 600;
  }

  .quick-actions {
    margin-top: 12px;
    display: flex;
    gap: 10px;
    width: 100%;
    justify-content: center;
  }

  .qa-btn {
    flex: 1;
    max-width: 96px;
    padding: 8px 6px;
    border-radius: var(--radius-sm);
    background-color: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 4px;
    font-size: 11.5px;
    color: var(--text-secondary);
  }

  .qa-btn:hover {
    background-color: var(--bg-hover);
    color: var(--text-primary);
  }

  .card {
    padding: 12px;
    border-radius: var(--radius-md);
    background-color: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .card-label {
    font-size: 12px;
    font-weight: 600;
    color: var(--text-muted);
  }

  .card-value {
    font-size: 13.5px;
    color: var(--text-primary);
    white-space: pre-wrap;
    word-break: break-word;
  }

  .muted {
    color: var(--text-muted);
  }

  .small {
    margin: 0;
    font-size: 12.5px;
  }

  .tabs {
    display: flex;
    gap: 6px;
  }

  .tabs button {
    flex: 1;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    font-size: 12px;
    font-weight: 600;
    color: var(--text-secondary);
    background-color: transparent;
  }

  .tabs button.active {
    background-color: color-mix(in srgb, var(--accent) 16%, transparent);
    color: var(--accent-text);
  }

  .media-grid {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 4px;
  }

  .media-tile {
    aspect-ratio: 1;
    border-radius: 6px;
    overflow: hidden;
    background-color: var(--tint);
  }

  .media-tile img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }

  .video-tile-placeholder {
    width: 100%;
    height: 100%;
    display: flex;
    align-items: center;
    justify-content: center;
    font-size: 11px;
    font-weight: 600;
    color: var(--text-secondary);
    background: var(--bg-panel);
  }

  .item-list {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .list-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    text-align: left;
  }

  .list-row:hover {
    background-color: var(--bg-hover);
  }

  .list-title {
    font-size: 12.5px;
    color: var(--text-primary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .list-title.link {
    color: var(--accent-text);
  }

  .list-sub {
    font-size: 11px;
    color: var(--text-muted);
    flex-shrink: 0;
  }

  .group-row {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 6px;
    border-radius: var(--radius-sm);
    text-align: left;
  }

  .group-row:hover {
    background-color: var(--bg-hover);
  }

  .group-name {
    font-size: 13.5px;
    color: var(--text-primary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .actions-card {
    padding: 6px;
    gap: 2px;
  }

  .action-row {
    padding: 9px 10px;
    border-radius: var(--radius-sm);
    text-align: left;
    font-size: 13.5px;
    color: var(--text-primary);
  }

  .action-row:hover {
    background-color: var(--bg-hover);
  }

  .action-row.danger {
    color: var(--danger);
  }
</style>
