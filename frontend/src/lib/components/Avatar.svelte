<script lang="ts">
  import { avatarUrl } from '../api/wa'
  import { avatarInitials, senderColor } from '../utils/format'

  interface Props {
    jid: string
    label: string
    size?: number
  }

  let { jid, label, size = 42 }: Props = $props()

  let loaded = $state(false)
  let failed = $state(false)
</script>

<div
  class="avatar"
  style:width="{size}px"
  style:height="{size}px"
  style:font-size="{Math.round(size * 0.34)}px"
  style:background-color={senderColor(jid)}
>
  <span class="initials" class:hidden={loaded}>{avatarInitials(label)}</span>
  {#key jid}
    {#if !failed}
      <img
        class="avatar-img"
        class:loaded
        src={avatarUrl(jid)}
        alt=""
        loading="lazy"
        decoding="async"
        onload={() => {
          loaded = true
          failed = false
        }}
        onerror={() => {
          loaded = false
          failed = true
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
