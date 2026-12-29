<script lang="ts">
  import type { store } from '../../../wailsjs/go/models'
  import { mediaFileUrl, mediaThumbUrl } from '../api/wa'
  import { chatsStore } from '../stores/chats.svelte'
  import Icon from './Icon.svelte'

  interface Props {
    message: store.Message
    onOpenLightbox: () => void
    onMediaLoaded?: () => void
  }

  let { message, onOpenLightbox, onMediaLoaded }: Props = $props()

  let media = $derived(message.media)
  let localFailed = $state(false)
  let status = $derived(localFailed ? 'error' : (media?.status ?? 'pending'))
  let errMsg = $derived(chatsStore.mediaErrors[`${message.chatId}:${message.id}`] ?? '')
  let loopingAnimation = $derived(message.type === 'video' && media?.isAnimated === true)
  let fileUrl = $derived(mediaFileUrl(message.chatId, message.id, message.type === 'sticker' || loopingAnimation))
  let thumbUrl = $derived(media?.hasThumb ? mediaThumbUrl(message.chatId, message.id) : '')

  function formatBytes(bytes: number): string {
    if (!bytes || bytes <= 0) return ''
    if (bytes < 1024) return `${bytes} B`
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
  }

  function documentType(name = '', mime = ''): string {
    const ext = name.match(/\.([a-z0-9]{1,5})$/i)?.[1] ?? mime.split('/').pop() ?? ''
    return ext.length <= 5 ? ext.toUpperCase() : ''
  }

  function formatDuration(sec: number): string {
    if (!sec || sec <= 0) return ''
    const m = Math.floor(sec / 60)
    const s = sec % 60
    return `${m}:${String(s).padStart(2, '0')}`
  }

  function triggerDownload(): void {
    localFailed = false
    void chatsStore.downloadMedia(message.chatId, message.id)
  }

  let loadedVideoDims = $state<{ width: number; height: number } | null>(null)

  $effect(() => {
    void message.id
    localFailed = false
    loadedVideoDims = null
  })

  function triggerOpen(): void {
    void chatsStore.openMedia(message.chatId, message.id)
  }

  let mediaDimensions = $derived.by(() => {
    const w = (media?.width ?? 0) > 0 ? (media?.width ?? 0) : (loadedVideoDims?.width ?? 0)
    const h = (media?.height ?? 0) > 0 ? (media?.height ?? 0) : (loadedVideoDims?.height ?? 0)
    if (w <= 0 || h <= 0) return null
    const scale = Math.min(1, 300 / w, 320 / h)
    return { width: Math.round(w * scale), height: Math.round(h * scale) }
  })
</script>

{#if message.type === 'sticker'}
  <div class="sticker-box">
    {#if status === 'error'}
      <button type="button" class="action-pill" onclick={triggerDownload}>Retry sticker</button>
    {:else}
      <img
        class="sticker-img"
        src={fileUrl}
        alt="Sticker"
        loading="lazy"
        decoding="async"
        onload={() => {
          localFailed = false
          onMediaLoaded?.()
        }}
        onerror={() => {
          localFailed = true
          onMediaLoaded?.()
        }}
      />
    {/if}
  </div>
{:else if message.type === 'image'}
  <div class="image-box">
    {#if status === 'ready'}
      <button
        type="button"
        class="img-btn"
        onclick={onOpenLightbox}
        aria-label="Open photo"
      >
        <img
          class="photo-img"
          src={fileUrl}
          alt={message.body || 'Photo'}
          width={mediaDimensions?.width}
          height={mediaDimensions?.height}
          style:aspect-ratio={mediaDimensions ? `${mediaDimensions.width} / ${mediaDimensions.height}` : undefined}
          loading="lazy"
          decoding="async"
          onload={() => onMediaLoaded?.()}
          onerror={() => {
            localFailed = true
            onMediaLoaded?.()
          }}
        />
      </button>
    {:else}
      <div
        class="thumb-frame"
        style:width={mediaDimensions ? `${mediaDimensions.width}px` : undefined}
        style:height={mediaDimensions ? `${mediaDimensions.height}px` : undefined}
        style:aspect-ratio={mediaDimensions ? `${mediaDimensions.width} / ${mediaDimensions.height}` : undefined}
      >
        {#if thumbUrl}
          <img
            class="thumb-img"
            src={thumbUrl}
            alt=""
            loading="lazy"
            decoding="async"
            onload={() => onMediaLoaded?.()}
          />
        {/if}
        <button
          type="button"
          class="overlay-btn"
          title="Download photo"
          disabled={status === 'downloading'}
          onclick={triggerDownload}
        >
          {#if status === 'downloading'}
            Downloading…
          {:else if status === 'error'}
            Retry
          {:else}
            ↓ {formatBytes(media?.size ?? 0) || 'Download'}
          {/if}
        </button>
      </div>
    {/if}
  </div>
{:else if loopingAnimation}
  <div class="sticker-box">
    {#if status === 'error'}
      <button type="button" class="action-pill" onclick={triggerDownload}>Retry animation</button>
    {:else}
      <button type="button" class="img-btn" aria-label="Open animation" onclick={onOpenLightbox}>
        <video class="sticker-img" src={fileUrl} autoplay muted loop playsinline
          aria-label="Animated GIF"
          onloadedmetadata={() => {
            localFailed = false
            onMediaLoaded?.()
          }}
          onerror={() => {
            localFailed = true
            onMediaLoaded?.()
          }}>
          <track kind="captions" />
        </video>
      </button>
    {/if}
  </div>
{:else if message.type === 'video'}
  <div class="video-box">
    <button type="button" class="video-open-btn viewer-btn" title="Open media viewer" aria-label="Open media viewer"
      onclick={(e) => {
        e.currentTarget.parentElement?.querySelector('video')?.pause()
        onOpenLightbox()
      }}>
      <Icon name="expand" size={16} />
    </button>
    {#if status === 'ready'}
      <video
        class="video-player"
        src={fileUrl}
        width={mediaDimensions?.width}
        height={mediaDimensions?.height}
        style:aspect-ratio={mediaDimensions ? `${mediaDimensions.width} / ${mediaDimensions.height}` : undefined}
        controls
        preload="metadata"
        onloadedmetadata={(e) => {
          const el = e.currentTarget
          if (el.videoWidth > 0 && el.videoHeight > 0) {
            loadedVideoDims = { width: el.videoWidth, height: el.videoHeight }
          }
          onMediaLoaded?.()
        }}
        onerror={() => {
          localFailed = true
          onMediaLoaded?.()
        }}
      >
        <track kind="captions" />
      </video>
      <button
        type="button"
        class="video-open-btn"
        title="Open in system player"
        aria-label="Open in system player"
        onclick={triggerOpen}
      >
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="M14 4h6v6M10 14 20 4M20 14v5a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h5" />
        </svg>
      </button>
    {:else}
      <div
        class="thumb-frame"
        style:width={mediaDimensions ? `${mediaDimensions.width}px` : undefined}
        style:height={mediaDimensions ? `${mediaDimensions.height}px` : undefined}
        style:aspect-ratio={mediaDimensions ? `${mediaDimensions.width} / ${mediaDimensions.height}` : undefined}
      >
        {#if thumbUrl}
          <img
            class="thumb-img"
            src={thumbUrl}
            alt="Video thumbnail"
            loading="lazy"
            decoding="async"
            onload={() => onMediaLoaded?.()}
          />
        {/if}
        <button
          type="button"
          class="overlay-btn"
          title="Download video"
          disabled={status === 'downloading'}
          onclick={triggerDownload}
        >
          {#if status === 'downloading'}
            Downloading…
          {:else if status === 'error'}
            Retry
          {:else}
            ▶ {formatBytes(media?.size ?? 0) || 'Load video'}
          {/if}
        </button>
        {#if media?.duration}
          <span class="duration-badge">{formatDuration(media.duration)}</span>
        {/if}
      </div>
    {/if}
  </div>
{:else if message.type === 'audio'}
  <div class="audio-box">
    {#if status === 'ready'}
      <audio
        class="audio-player"
        src={fileUrl}
        controls
        preload="metadata"
        onloadedmetadata={() => onMediaLoaded?.()}
        onerror={() => {
          localFailed = true
          onMediaLoaded?.()
        }}
      ></audio>
    {:else}
      <button
        type="button"
        class="audio-load-btn"
        disabled={status === 'downloading'}
        onclick={triggerDownload}
      >
        <span class="audio-icon">{status === 'downloading' ? '…' : '▶'}</span>
        <span class="audio-meta">
          <span class="audio-title">{media?.isPtt ? 'Voice message' : 'Audio'}</span>
          <span class="audio-sub">
            {#if status === 'downloading'}
              Downloading…
            {:else}
              {[formatDuration(media?.duration ?? 0), formatBytes(media?.size ?? 0)]
                .filter(Boolean)
                .join(' · ') || 'Click to play'}
            {/if}
          </span>
        </span>
      </button>
    {/if}
  </div>
{:else if message.type === 'document'}
  <div class="doc-box">
    <div class="doc-icon"><Icon name="file" size={24} /></div>
    <div class="doc-info">
      <div class="doc-name" title={media?.fileName || message.body || 'Document'}>
        {media?.fileName || message.body || 'Document'}
      </div>
      <div class="doc-sub">
        {[formatBytes(media?.size ?? 0), documentType(media?.fileName, media?.mime)]
          .filter(Boolean)
          .join(' · ')}
      </div>
    </div>
    <button
      type="button"
      class="doc-btn"
      disabled={status === 'downloading'}
      onclick={status === 'ready' ? triggerOpen : triggerDownload}
    >
      {#if status === 'downloading'}
        …
      {:else if status === 'ready'}
        Open
      {:else}
        ↓
      {/if}
    </button>
  </div>
{/if}

{#if errMsg}
  <div class="media-err">{errMsg}</div>
{/if}

<style>
  .sticker-box {
    display: flex;
    align-items: center;
    justify-content: center;
    min-width: 96px;
    min-height: 96px;
  }

  .sticker-img {
    max-width: 164px;
    max-height: 164px;
    width: auto;
    height: auto;
    display: block;
    object-fit: contain;
  }

  .image-box,
  .video-box {
    position: relative;
  }

  .img-btn {
    display: block;
    padding: 0;
    border-radius: 6px;
    overflow: hidden;
    max-width: 300px;
  }

  .photo-img {
    display: block;
    max-width: 300px;
    max-height: 320px;
    width: auto;
    height: auto;
    border-radius: 6px;
    object-fit: cover;
  }

  .thumb-frame {
    position: relative;
    width: 240px;
    min-height: 150px;
    max-height: 260px;
    border-radius: 6px;
    overflow: hidden;
    background-color: var(--tint-strong);
    display: flex;
    align-items: center;
    justify-content: center;
  }

  .thumb-img {
    width: 100%;
    height: 100%;
    max-height: 260px;
    object-fit: cover;
    filter: blur(4px) brightness(0.75);
    transform: scale(1.04);
  }


  .overlay-btn {
    position: absolute;
    padding: 7px 14px;
    border-radius: 999px;
    background-color: rgba(11, 20, 26, 0.82);
    border: 1px solid rgba(255, 255, 255, 0.16);
    color: #fff;
    font-size: 12.5px;
    font-weight: 600;
  }

  .overlay-btn:hover:not(:disabled) {
    background-color: rgba(11, 20, 26, 0.95);
  }

  .duration-badge {
    position: absolute;
    left: 8px;
    bottom: 8px;
    padding: 2px 6px;
    border-radius: 4px;
    background-color: rgba(0, 0, 0, 0.65);
    color: #fff;
    font-size: 11px;
    font-weight: 500;
  }

  .video-player {
    display: block;
    max-width: 300px;
    max-height: 320px;
    width: auto;
    height: auto;
    border-radius: 6px;
    background-color: #000;
  }

  .video-open-btn {
    position: absolute;
    top: 8px;
    right: 8px;
    width: 28px;
    height: 28px;
    border-radius: 999px;
    background-color: rgba(11, 20, 26, 0.72);
    border: 1px solid rgba(255, 255, 255, 0.16);
    color: #fff;
    display: flex;
    align-items: center;
    justify-content: center;
    opacity: 0;
    transition: opacity 120ms ease, background-color 120ms ease;
  }

  .viewer-btn {
    left: 8px;
    right: auto;
    z-index: 1;
  }

  .video-box:hover .video-open-btn,
  .video-open-btn:focus-visible {
    opacity: 1;
  }

  .video-open-btn:hover {
    background-color: rgba(11, 20, 26, 0.92);
  }

  .audio-box {
    min-width: 220px;
    margin-bottom: 2px;
  }

  .audio-player {
    width: 240px;
    height: 36px;
  }

  .audio-load-btn {
    width: 100%;
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 6px 8px;
    border-radius: 6px;
    background-color: var(--tint);
    color: var(--text-primary);
    text-align: left;
  }

  .audio-load-btn:hover:not(:disabled) {
    background-color: var(--tint-strong);
  }

  .audio-icon {
    width: 30px;
    height: 30px;
    border-radius: 50%;
    background-color: var(--accent);
    color: var(--on-accent);
    display: flex;
    align-items: center;
    justify-content: center;
    font-size: 12px;
    font-weight: 700;
    flex-shrink: 0;
  }

  .audio-meta {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }

  .audio-title {
    font-size: 13px;
    font-weight: 500;
  }

  .audio-sub {
    font-size: 11.5px;
    color: var(--text-secondary);
  }

  .doc-box {
    display: flex;
    align-items: center;
    gap: 10px;
    min-width: 220px;
    max-width: 320px;
    padding: 8px 10px;
    border-radius: 6px;
    background-color: var(--tint);
    margin-bottom: 4px;
  }

  .doc-icon {
    color: var(--text-secondary);
    flex-shrink: 0;
  }

  .doc-info {
    flex: 1;
    min-width: 0;
  }

  .doc-name {
    font-size: 13px;
    font-weight: 500;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .doc-sub {
    font-size: 11px;
    color: var(--text-secondary);
  }

  .doc-btn {
    padding: 5px 10px;
    border-radius: var(--radius-sm);
    background-color: var(--tint-strong);
    color: var(--text-primary);
    font-size: 12px;
    font-weight: 600;
    flex-shrink: 0;
  }

  .doc-btn:hover:not(:disabled) {
    filter: brightness(1.15);
  }

  .action-pill {
    padding: 6px 12px;
    border-radius: 999px;
    background-color: var(--bg-elevated);
    color: var(--text-primary);
    font-size: 12px;
  }

  .media-err {
    margin-top: 3px;
    font-size: 11.5px;
    color: var(--danger);
  }
</style>
