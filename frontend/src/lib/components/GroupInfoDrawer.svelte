<script lang="ts">
  import { untrack } from 'svelte'
  import type { wa } from '../../../wailsjs/go/models'
  import { getGroupInfo } from '../api/wa'
  import Avatar from './Avatar.svelte'

  interface Props {
    chatId: string | null
    chatName: string
    onClose: () => void
  }

  let { chatId, chatName, onClose }: Props = $props()

  let info = $state<wa.GroupInfo | null>(null)
  let loading = $state(false)
  let error = $state('')

  $effect(() => {
    const id = chatId
    if (!id) {
      info = null
      error = ''
      return
    }
    untrack(() => {
      loading = true
      error = ''
      info = null
      void getGroupInfo(id)
        .then((res) => {
          if (chatId === id) info = res
        })
        .catch((err) => {
          if (chatId === id) error = err instanceof Error ? err.message : String(err)
        })
        .finally(() => {
          if (chatId === id) loading = false
        })
    })
  })
</script>

{#if chatId}
  <aside class="drawer" aria-label="Group info">
    <header class="drawer-head">
      <h3>Group info</h3>
      <button type="button" class="close-btn" aria-label="Close group info" onclick={onClose}>✕</button>
    </header>

    <div class="drawer-body">
      <div class="hero">
        <Avatar jid={chatId} label={info?.name || chatName} size={72} />
        <div class="hero-name">{info?.name || chatName}</div>
        {#if info}
          <div class="hero-sub">Group · {info.participantCount} participants</div>
        {/if}
      </div>

      {#if loading}
        <div class="status">Loading group info…</div>
      {:else if error}
        <div class="status error">{error}</div>
      {:else if info}
        {#if info.topic}
          <section class="section">
            <div class="section-label">Description</div>
            <p class="topic">{info.topic}</p>
          </section>
        {/if}

        <section class="section">
          <div class="section-label">{info.participants.length} participants</div>
          <div class="participant-list">
            {#each info.participants as p (p.jid)}
              <div class="participant-row">
                <Avatar jid={p.jid} label={p.name} size={34} />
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
    height: 56px;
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
    background: rgba(0, 168, 132, 0.16);
    color: var(--accent);
  }

  .badge.owner {
    background: rgba(245, 184, 65, 0.18);
    color: #e5a93c;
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
