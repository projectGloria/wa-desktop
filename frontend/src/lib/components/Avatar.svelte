<script lang="ts">
  import { avatarUrl } from '../api/wa'
  import { chatsStore } from '../stores/chats.svelte'
  import { avatarInitials, senderColor } from '../utils/format'

  interface Props {
    jid: string
    label: string
    size?: number
    onPreview?: (url: string, label: string) => void
  }

  let { jid, label, size = 42, onPreview }: Props = $props()

  let version = $derived(chatsStore.avatarVersions[jid] ?? 0)
  let avatarKey = $derived(`${jid}:${version}`)
  let src = $derived(avatarUrl(jid, version))
  let fullSrc = $derived(avatarUrl(jid, version, true))

  let loadedKey = $state('')
  let failedKey = $state('')
  let loaded = $derived(loadedKey === avatarKey)
  let failed = $derived(failedKey === avatarKey)
  let clickable = $derived(Boolean(onPreview && loaded))

  function handleClick(e: MouseEvent): void {
    if (!clickable || !onPreview) return
    e.stopPropagation()
    onPreview(fullSrc, label)
  }

  function handleKeydown(e: KeyboardEvent): void {
    if (!clickable || !onPreview) return
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault()
      e.stopPropagation()
      onPreview(fullSrc, label)
    }
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
<div
  class="avatar"
  class:clickable
  style:width="{size}px"
  style:height="{size}px"
  style:font-size="{Math.round(size * 0.34)}px"
  style:background-color={senderColor(jid)}
  role={clickable ? 'button' : undefined}
  tabindex={clickable ? 0 : undefined}
  title={clickable ? `View ${label}'s photo` : undefined}
  aria-label={clickable ? `View ${label}'s photo` : undefined}
  onclick={clickable ? handleClick : undefined}
  onkeydown={clickable ? handleKeydown : undefined}
>
  <span class="initials" class:hidden={loaded}>{avatarInitials(label)}</span>
  {#key avatarKey}
    {#if !failed}
      <img
        class="avatar-img"
        class:loaded
        {src}
        alt=""
        loading="lazy"
        decoding="async"
        onload={() => {
          loadedKey = avatarKey
          if (failedKey === avatarKey) failedKey = ''
        }}
        onerror={() => {
          if (loadedKey === avatarKey) loadedKey = ''
          failedKey = avatarKey
        }}
      />
    {/if}
  {/key}
</div>

<style>
  .avatar {
    position: relative;
    border-radius: 50%;
    overflow: hidden;
    flex-shrink: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    color: #111b21;
    font-weight: 700;
    letter-spacing: 0.02em;
  }

  .avatar.clickable {
    cursor: pointer;
    transition: transform 120ms ease, filter 120ms ease;
  }

  .avatar.clickable:hover {
    filter: brightness(1.08);
    transform: scale(1.04);
  }

  .avatar.clickable:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
  }

  .initials.hidden {
    opacity: 0;
  }

  .avatar-img {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: cover;
    opacity: 0;
    transition: opacity 140ms ease;
  }

  .avatar-img.loaded {
    opacity: 1;
  }
</style>
