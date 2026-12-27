<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import type { store } from '../../../wailsjs/go/models'
  import { WindowFullscreen, WindowIsFullscreen, WindowUnfullscreen } from '../../../wailsjs/runtime/runtime'
  import { adjacentMedia, mediaFileUrl, saveMediaAs } from '../api/wa'
  import Icon from './Icon.svelte'

  let { initial, onClose }: { initial: store.Message; onClose: () => void } = $props()
  let dialog: HTMLDialogElement
  let item = $state(untrack(() => initial))
  let previous = $state<store.Message | null>(null)
  let next = $state<store.Message | null>(null)
  let url = $derived(mediaFileUrl(item.chatId, item.id, true))
  let video = $derived(item.type === 'video')
  let zoom = $state(1)
  let x = $state(0)
  let y = $state(0)
  let image = $state<HTMLImageElement>()
  let drag: { x: number; y: number } | null = null
  let loading = $state(true)
  let failed = $state(false)
  let saving = $state(false)
  let notice = $state('')
  let retry = $state(0)
  let fullscreen = $state(false)
  let originalMode = $state<boolean | null>(null)

  function toggleFullscreen() {
    if (originalMode === null) return
    if (fullscreen) WindowUnfullscreen()
    else WindowFullscreen()
    fullscreen = !fullscreen
  }

  onMount(() => {
    const node = dialog
    node.showModal()
    void WindowIsFullscreen().then((mode) => {
      originalMode = fullscreen = mode
    })
    return () => {
      if (originalMode !== null && originalMode !== fullscreen) toggleFullscreen()
      node.close()
    }
  })

  $effect(() => {
    const { chatId, id } = item
    let active = true
    previous = next = null
    Promise.all([adjacentMedia(chatId, id, false), adjacentMedia(chatId, id, true)])
      .then(([older, newer]) => {
        if (!active) return
        previous = older
        next = newer
      })
      .catch(() => { if (active) notice = 'Could not load nearby media' })
    return () => { active = false }
  })

  function change(target: store.Message | null) {
    if (!target || saving) return
    item = target
    loading = true
    failed = false
    notice = ''
    drag = null
    scale(1)
    retry++
  }

  function scale(value: number) {
    zoom = Math.max(1, Math.min(5, value))
    if (zoom === 1) x = y = 0
    else pan(x, y)
  }

  function pan(dx: number, dy: number) {
    if (!image) return
    const limitX = image.clientWidth * (zoom - 1) / 2
    const limitY = image.clientHeight * (zoom - 1) / 2
    x = Math.max(-limitX, Math.min(limitX, dx))
    y = Math.max(-limitY, Math.min(limitY, dy))
  }

  function keydown(e: KeyboardEvent) {
    e.stopPropagation()
    if (e.ctrlKey || e.metaKey || e.altKey || e.target instanceof HTMLVideoElement) return
    switch (e.key) {
      case 'f': case 'F': toggleFullscreen(); break
      case 'ArrowLeft': change(previous); break
      case 'ArrowRight': change(next); break
      case '+': case '=': if (!video) scale(zoom + 0.5); break
      case '-': if (!video) scale(zoom - 0.5); break
      case '0': scale(1); break
      default: return
    }
    e.preventDefault()
  }

  async function download() {
    saving = true
    notice = ''
    try {
      if (await saveMediaAs(item.chatId, item.id)) notice = 'Attachment saved'
    } catch (err) {
      notice = 'Could not save attachment: ' + String(err)
    } finally {
      saving = false
    }
  }
</script>

<dialog bind:this={dialog} class:fullscreen aria-label="Media viewer" onkeydown={keydown}
  oncancel={(e) => { e.preventDefault(); onClose() }}>
  <header>
    <div class="details">
      <strong>{item.fromMe ? 'You' : item.senderName || item.senderJid.split('@')[0]}</strong>
      <time>{new Date(item.timestamp * 1000).toLocaleString()}</time>
    </div>
    {#if !video && !failed}
      <button title="Zoom out (−)" aria-label="Zoom out" disabled={zoom === 1} onclick={() => scale(zoom - 0.5)}>−</button>
      <button class="percent" title="Reset zoom (0)" onclick={() => scale(1)}>{zoom * 100}%</button>
      <button title="Zoom in (+)" aria-label="Zoom in" disabled={zoom === 5} onclick={() => scale(zoom + 0.5)}>+</button>
    {/if}
    <button title={fullscreen ? 'Exit full screen (F)' : 'Full screen (F)'}
      aria-label={fullscreen ? 'Exit full screen' : 'Full screen'} disabled={originalMode === null} onclick={toggleFullscreen}>
      <Icon name={fullscreen ? 'shrink' : 'expand'} size={20} />
    </button>
    <button title="Download attachment" aria-label="Download attachment" disabled={saving} onclick={download}>
      {#if saving}…{:else}<Icon name="download" size={21} />{/if}
    </button>
    <button title="Close (Esc)" aria-label="Close media viewer" onclick={onClose}><Icon name="close" size={21} /></button>
  </header>
  <div class="stage">
    {#key retry}
      {#if failed}
        <div>Could not load media <button class="retry" onclick={() => change(item)}>Retry</button></div>
      {:else if video}
        <video src={url} controls playsinline autoplay muted={!!item.media?.isAnimated} loop={!!item.media?.isAnimated}
          onloadeddata={() => (loading = false)} onerror={() => (failed = true)}>
          <track kind="captions" />
        </video>
      {:else}
        <img bind:this={image} src={url} alt={item.body || 'Photo'} draggable="false"
          style:transform={`translate(${x}px, ${y}px) scale(${zoom})`}
          style:cursor={zoom > 1 ? 'grab' : 'zoom-in'}
          onload={() => (loading = false)} onerror={() => (failed = true)}
          ondblclick={() => scale(zoom === 1 ? 2 : 1)}
          onwheel={(e) => scale(zoom + (e.deltaY < 0 ? 0.5 : -0.5))}
          onpointerdown={(e) => {
            if (zoom === 1) return
            drag = { x: e.clientX - x, y: e.clientY - y }
            e.currentTarget.setPointerCapture(e.pointerId)
          }}
          onpointermove={(e) => { if (drag) pan(e.clientX - drag.x, e.clientY - drag.y) }}
          onlostpointercapture={() => (drag = null)}
        />
      {/if}
      {#if loading && !failed}<span role="status">Loading…</span>{/if}
    {/key}
    <button class="nav left" title="Previous (←)" aria-label="Previous media" disabled={!previous || saving}
      onclick={() => change(previous)}><Icon name="previous" size={24} /></button>
    <button class="nav right" title="Next (→)" aria-label="Next media" disabled={!next || saving}
      onclick={() => change(next)}><Icon name="next" size={24} /></button>
  </div>
  <footer>
    {#if notice}<div role="status">{notice}</div>{/if}
    {#if item.body}<p>{item.body}</p>{/if}
  </footer>
</dialog>

<style>
  dialog {
    position: fixed;
    inset: var(--titlebar-height) 0 0;
    width: 100%;
    height: calc(100% - var(--titlebar-height));
    max-width: none;
    max-height: none;
    margin: 0;
    border: 0;
    padding: 0;
    color: white;
    background: #0a1014;
  }
  dialog[open] { display: grid; grid-template-rows: auto minmax(0, 1fr) auto; }
  dialog.fullscreen { inset: 0; height: 100%; }
  dialog::backdrop { background: transparent; }
  header { display: flex; gap: 4px; align-items: center; padding: 12px 18px; background: #131c22; }
  .details { display: grid; min-width: 0; margin-right: auto; gap: 3px; }
  strong, time { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  time { font-size: 12px; color: #b1bec5; }
  button {
    display: grid;
    place-items: center;
    flex: none;
    width: 38px;
    height: 38px;
    border-radius: 50%;
    color: inherit;
    font-size: 22px;
  }
  button:hover:enabled { background: #ffffff21; }
  button:disabled { opacity: 0.3; }
  .percent, .retry { display: inline-grid; width: 58px; font-size: 14px; border-radius: 8px; }
  .stage { position: relative; display: flex; align-items: center; justify-content: center; overflow: hidden; }
  img, video { max-width: 100%; max-height: 100%; object-fit: contain; }
  img { touch-action: none; user-select: none; }
  video { width: 100%; height: 100%; }
  span { position: absolute; pointer-events: none; }
  .nav { position: absolute; top: 50%; transform: translateY(-50%); background: #0009; }
  .nav:hover:enabled { background: #344149; }
  .left { left: 12px; }
  .right { right: 12px; }
  footer { max-height: 20vh; overflow: auto; text-align: center; overflow-wrap: anywhere; }
  footer div { color: #88dec8; padding: 8px; }
  p { padding: 14px 8%; white-space: pre-wrap; user-select: text; }
</style>
