<script lang="ts">
  import { untrack } from 'svelte'
  import { wa } from '../../../wailsjs/go/models'
  import {
    getGroupInfo,
    pickAndSetGroupPhoto,
    removeGroupPhoto,
    updateGroupName,
    updateGroupTopic,
  } from '../api/wa'
  import { chatsStore } from '../stores/chats.svelte'
  import Avatar from './Avatar.svelte'

  interface Props {
    chatId: string | null
    chatName: string
    onClose: () => void
    onPreviewAvatar?: (url: string, caption: string) => void
  }

  let { chatId, chatName, onClose, onPreviewAvatar }: Props = $props()

  let info = $state<wa.GroupInfo | null>(null)
  let loading = $state(false)
  let error = $state('')
  let saving = $state(false)

  let editingName = $state(false)
  let nameDraft = $state('')
  let editingTopic = $state(false)
  let topicDraft = $state('')
  let loadSeq = 0

  async function loadInfo(id: string): Promise<void> {
    const seq = ++loadSeq
    loading = true
    error = ''
    try {
      const res = await getGroupInfo(id)
      if (seq === loadSeq && chatId === id) info = res
    } catch (err) {
      if (seq === loadSeq && chatId === id) error = err instanceof Error ? err.message : String(err)
    } finally {
      if (seq === loadSeq && chatId === id) loading = false
    }
  }

  $effect(() => {
    const id = chatId
    if (!id) {
      info = null
      error = ''
      editingName = false
      editingTopic = false
      return
    }
    untrack(() => {
      info = null
      editingName = false
      editingTopic = false
      void loadInfo(id)
    })
  })

  function startEditName(): void {
    nameDraft = info?.name || chatName
    editingName = true
  }

  async function saveName(): Promise<void> {
    if (!chatId || saving) return
    const next = nameDraft.trim()
    if (!next) return
    saving = true
    try {
      await updateGroupName(chatId, next)
      if (info) info = wa.GroupInfo.createFrom({ ...info, name: next })
      editingName = false
      chatsStore.showToast('Group name updated')
    } catch (err) {
      chatsStore.showToast(err instanceof Error ? err.message : String(err), true)
    } finally {
      saving = false
    }
  }

  function startEditTopic(): void {
    topicDraft = info?.topic ?? ''
    editingTopic = true
  }

  function focusField(node: HTMLElement): void {
    node.focus()
  }

  // Escape cancels the edit instead of closing the drawer.
  function cancelOnEscape(e: KeyboardEvent): void {
    if (e.key !== 'Escape') return
    e.preventDefault()
    editingName = false
    editingTopic = false
  }

  async function saveTopic(): Promise<void> {
    if (!chatId || saving) return
    const next = topicDraft.trim()
    saving = true
    try {
      await updateGroupTopic(chatId, next)
      if (info) info = wa.GroupInfo.createFrom({ ...info, topic: next })
      editingTopic = false
      chatsStore.showToast('Group description updated')
    } catch (err) {
      chatsStore.showToast(err instanceof Error ? err.message : String(err), true)
    } finally {
      saving = false
    }
  }

  async function changeGroupPhoto(): Promise<void> {
    if (!chatId || saving) return
    saving = true
    try {
      const updated = await pickAndSetGroupPhoto(chatId)
      if (updated) {
        chatsStore.bumpAvatarVersion(chatId)
        chatsStore.showToast('Group icon updated')
      }
    } catch (err) {
      chatsStore.showToast(err instanceof Error ? err.message : String(err), true)
    } finally {
      saving = false
    }
  }

  async function clearGroupPhoto(): Promise<void> {
    if (!chatId || saving) return
    saving = true
    try {
      await removeGroupPhoto(chatId)
      chatsStore.bumpAvatarVersion(chatId)
      chatsStore.showToast('Group icon removed')
    } catch (err) {
      chatsStore.showToast(err instanceof Error ? err.message : String(err), true)
    } finally {
      saving = false
    }
  }
</script>

<svelte:window
  onkeydown={(e) => {
    if (!e.defaultPrevented && chatId && e.key === 'Escape') {
      e.preventDefault()
      onClose()
    }
  }}
/>

{#if chatId}
  <aside class="drawer" aria-label="Group info">
    <header class="drawer-head">
      <h3>Group info</h3>
      <button type="button" class="close-btn" aria-label="Close group info" onclick={onClose}>✕</button>
    </header>

    <div class="drawer-body">
      <div class="hero">
        <Avatar
          jid={chatId}
          label={info?.name || chatName}
          size={76}
          onPreview={onPreviewAvatar}
        />

        {#if info?.canEditInfo}
          <div class="photo-actions">
            <button type="button" class="mini-btn" disabled={saving} onclick={changeGroupPhoto}>
              Change icon
            </button>
            <button type="button" class="mini-btn muted" disabled={saving} onclick={clearGroupPhoto}>
              Remove
            </button>
          </div>
        {/if}

        {#if editingName}
          <form
            class="inline-form"
            onsubmit={(e) => {
              e.preventDefault()
              void saveName()
            }}
          >
            <input
              type="text"
              class="edit-input"
              use:focusField
              onkeydown={cancelOnEscape}
              bind:value={nameDraft}
              disabled={saving}
              maxlength="100"
              placeholder="Group name"
            />
            <div class="inline-actions">
              <button type="button" class="mini-btn muted" onclick={() => (editingName = false)}>
                Cancel
              </button>
              <button type="submit" class="mini-btn accent" disabled={saving || !nameDraft.trim()}>
                Save
              </button>
            </div>
          </form>
        {:else}
          <div class="hero-name-row">
            <div class="hero-name">{info?.name || chatName}</div>
            {#if info?.canEditInfo}
              <button
                type="button"
                class="edit-link"
                title="Edit group name"
                onclick={startEditName}
              >
                Edit
              </button>
            {/if}
          </div>
        {/if}

        {#if info}
          <div class="hero-sub">Group · {info.participantCount} participants</div>
        {/if}
      </div>

      {#if loading}
        <div class="status">Loading group info…</div>
      {:else if error}
        <div class="status error">{error}</div>
      {:else if info}
        {#if info.topic || info.canEditInfo}
          <section class="section">
            <div class="section-head">
              <div class="section-label">Description</div>
              {#if info.canEditInfo && !editingTopic}
                <button type="button" class="edit-link" onclick={startEditTopic}>
                  {info.topic ? 'Edit' : 'Add'}
                </button>
              {/if}
            </div>
            {#if editingTopic}
              <div class="inline-form">
                <textarea
                  class="edit-textarea"
                  use:focusField
                  onkeydown={cancelOnEscape}
                  rows="3"
                  bind:value={topicDraft}
                  disabled={saving}
                  placeholder="Write a group description…"
                ></textarea>
                <div class="inline-actions">
                  <button type="button" class="mini-btn muted" onclick={() => (editingTopic = false)}>
                    Cancel
                  </button>
                  <button type="button" class="mini-btn accent" disabled={saving} onclick={saveTopic}>
                    Save
                  </button>
                </div>
              </div>
            {:else if info.topic}
              <p class="topic">{info.topic}</p>
            {:else}
              <p class="topic empty">No description set.</p>
            {/if}
          </section>
        {/if}

        <section class="section">
          <div class="section-label">{info.participants.length} participants</div>
          <div class="participant-list">
            {#each info.participants as p (p.jid)}
              <div class="participant-row">
                <Avatar jid={p.jid} label={p.name} size={34} onPreview={onPreviewAvatar} />
                <div class="p-meta">
                  <div class="p-name">{p.name}</div>
                  {#if p.phone && p.phone !== p.name}
                    <div class="p-phone">{p.phone}</div>
                  {/if}
                </div>
                {#if p.isSuperAdmin}
                  <span class="badge owner">Owner</span>
                {:else if p.isAdmin}
                  <span class="badge admin">Admin</span>
                {/if}
              </div>
            {/each}
          </div>
        </section>
      {/if}
    </div>
  </aside>
{/if}

<style>
  .drawer {
    width: 300px;
    flex-shrink: 0;
    background: var(--bg-panel);
    border-left: 1px solid var(--border-subtle);
    display: flex;
    flex-direction: column;
    min-height: 0;
  }

  .drawer-head {
    height: 54px;
    padding: 0 14px;
    border-bottom: 1px solid var(--border-subtle);
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-shrink: 0;
  }

  .drawer-head h3 {
    margin: 0;
    font-size: 14px;
    font-weight: 600;
    color: var(--text-primary);
  }

  .close-btn {
    width: 28px;
    height: 28px;
    border-radius: 6px;
    color: var(--text-secondary);
    display: flex;
    align-items: center;
    justify-content: center;
  }

  .close-btn:hover {
    background: var(--bg-hover);
    color: var(--text-primary);
  }

  .drawer-body {
    flex: 1;
    overflow-y: auto;
    padding: 16px 14px;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }

  .hero {
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    gap: 8px;
    padding-bottom: 12px;
    border-bottom: 1px solid var(--border-subtle);
  }

  .hero-name-row {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    max-width: 100%;
  }

  .hero-name {
    font-size: 15px;
    font-weight: 600;
    color: var(--text-primary);
    word-break: break-word;
  }

  .hero-sub {
    font-size: 12px;
    color: var(--text-secondary);
  }

  .photo-actions {
    display: flex;
    align-items: center;
    gap: 6px;
  }

  .section-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .edit-link {
    font-size: 11.5px;
    font-weight: 600;
    color: var(--accent-text);
    padding: 2px 6px;
    border-radius: 4px;
    flex-shrink: 0;
  }

  .edit-link:hover {
    background: var(--bg-hover);
  }

  .inline-form {
    width: 100%;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .edit-input,
  .edit-textarea {
    width: 100%;
    padding: 7px 9px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-strong);
    background: var(--bg-app);
    color: var(--text-primary);
    font: inherit;
    font-size: 13px;
    outline: none;
    resize: vertical;
  }

  .edit-input:focus,
  .edit-textarea:focus {
    border-color: var(--accent);
  }

  .inline-actions {
    display: flex;
    justify-content: flex-end;
    gap: 6px;
  }

  .mini-btn {
    padding: 4px 10px;
    border-radius: var(--radius-sm);
    font-size: 11.5px;
    font-weight: 600;
    background: var(--bg-elevated);
    color: var(--text-primary);
  }

  .mini-btn:hover:not(:disabled) {
    background: var(--bg-hover);
  }

  .mini-btn.accent {
    background: var(--accent);
    color: var(--on-accent);
  }

  .mini-btn.muted {
    background: transparent;
    color: var(--text-secondary);
  }

  .mini-btn:disabled {
    opacity: 0.5;
  }

  .topic.empty {
    color: var(--text-muted);
    font-style: italic;
  }

  .section {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .section-label {
    font-size: 11px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--text-muted);
  }

  .topic {
    margin: 0;
    font-size: 13px;
    color: var(--text-secondary);
    white-space: pre-wrap;
    word-break: break-word;
    user-select: text;
  }

  .participant-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .participant-row {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 4px 2px;
  }

  .p-meta {
    flex: 1;
    min-width: 0;
  }

  .p-name {
    font-size: 13px;
    color: var(--text-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .p-phone {
    font-size: 11px;
    color: var(--text-muted);
  }

  .badge {
    font-size: 10px;
    font-weight: 600;
    padding: 2px 6px;
    border-radius: 4px;
    flex-shrink: 0;
  }

  .badge.admin {
    background: color-mix(in srgb, var(--accent) 16%, transparent);
    color: var(--accent-text);
  }

  .badge.owner {
    background: rgba(245, 184, 65, 0.18);
    color: color-mix(in srgb, #e5a93c var(--sender-mix), #000);
  }

  .status {
    text-align: center;
    font-size: 13px;
    color: var(--text-muted);
    padding: 16px 0;
  }

  .status.error {
    color: var(--danger);
  }
</style>
