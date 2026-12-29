<script lang="ts">
  import { editVideoOnBackend, type VideoEditOptions } from '../api/wa'
  import { dialogFocus } from '../utils/dialog'

  interface Props {
    file: File
    onApply: (edited: File) => void
    onClose: () => void
  }

  let { file, onApply, onClose }: Props = $props()

  type CropMode = VideoEditOptions['crop']
  const CROPS: { id: CropMode; label: string; ratio: number | null }[] = [
    { id: 'original', label: 'Original', ratio: null },
    { id: '9:16', label: '9:16', ratio: 9 / 16 },
    { id: '4:5', label: '4:5', ratio: 4 / 5 },
    { id: '1:1', label: '1:1', ratio: 1 },
    { id: '16:9', label: '16:9', ratio: 16 / 9 },
  ]

  let videoEl = $state<HTMLVideoElement>()
  let previewCanvas = $state<HTMLCanvasElement>()
  let objectUrl = $state('')
  let duration = $state(0)
  let videoWidth = $state(0)
  let videoHeight = $state(0)
  let start = $state(0)
  let end = $state(0)
  let rotate = $state<0 | 90 | 180 | 270>(0)
  let crop = $state<CropMode>('original')
  let mute = $state(false)
  let playing = $state(false)
  let busy = $state(false)
  let status = $state('')
  let error = $state('')
  let abortCtrl: AbortController | null = null

  let hasChanges = $derived(
    duration > 0 &&
      (start > 0.05 ||
        end < duration - 0.05 ||
        rotate !== 0 ||
        crop !== 'original' ||
        mute),
  )

  let outputDims = $derived.by(() => {
    if (!videoWidth || !videoHeight) return { width: 320, height: 180 }
    const rotatedW = rotate === 90 || rotate === 270 ? videoHeight : videoWidth
    const rotatedH = rotate === 90 || rotate === 270 ? videoWidth : videoHeight
    const preset = CROPS.find((c) => c.id === crop)?.ratio ?? null
    let w = rotatedW
    let h = rotatedH
    if (preset) {
      if (w / h > preset) {
        w = Math.round(h * preset)
      } else {
        h = Math.round(w / preset)
      }
    }
    w = Math.max(2, w - (w % 2))
    h = Math.max(2, h - (h % 2))
    return { width: w, height: h }
  })

  $effect(() => {
    const url = URL.createObjectURL(file)
    objectUrl = url
    return () => {
      abortCtrl?.abort()
      URL.revokeObjectURL(url)
    }
  })

  function drawFrameToCanvas(
    ctx: CanvasRenderingContext2D,
    canvasW: number,
    canvasH: number,
    vid: HTMLVideoElement,
  ): void {
    const srcW = vid.videoWidth
    const srcH = vid.videoHeight
    if (!srcW || !srcH) return
    const rotatedW = rotate === 90 || rotate === 270 ? srcH : srcW
    const rotatedH = rotate === 90 || rotate === 270 ? srcW : srcH
    const scale = Math.max(canvasW / rotatedW, canvasH / rotatedH)

    ctx.clearRect(0, 0, canvasW, canvasH)
    ctx.save()
    ctx.translate(canvasW / 2, canvasH / 2)
    ctx.rotate((rotate * Math.PI) / 180)
    ctx.scale(scale, scale)
    ctx.drawImage(vid, -srcW / 2, -srcH / 2, srcW, srcH)
    ctx.restore()
  }

  function renderPreview(): void {
    const c = previewCanvas
    const v = videoEl
    if (!c || !v || !videoWidth || !videoHeight) return
    const maxW = 360
    const maxH = 320
    const scale = Math.min(1, maxW / outputDims.width, maxH / outputDims.height)
    const cw = Math.max(2, Math.round(outputDims.width * scale))
    const ch = Math.max(2, Math.round(outputDims.height * scale))
    if (c.width !== cw || c.height !== ch) {
      c.width = cw
      c.height = ch
    }
    const ctx = c.getContext('2d')
    if (ctx) drawFrameToCanvas(ctx, cw, ch, v)
  }

  $effect(() => {
    void rotate
    void crop
    void videoWidth
    void videoHeight
    renderPreview()
  })

  $effect(() => {
    const v = videoEl
    if (!v || !playing || busy) return
    if (v.currentTime < start || v.currentTime >= end) {
      v.currentTime = start
    }
    v.muted = mute
    void v.play().catch(() => {
      playing = false
    })
    let raf = 0
    const loop = () => {
      if (v.currentTime >= end) {
        v.currentTime = start
      }
      renderPreview()
      raf = requestAnimationFrame(loop)
    }
    raf = requestAnimationFrame(loop)
    return () => {
      cancelAnimationFrame(raf)
      v.pause()
    }
  })

  function handleLoaded(): void {
    const v = videoEl
    if (!v) return
    videoWidth = v.videoWidth
    videoHeight = v.videoHeight
    duration = Number.isFinite(v.duration) && v.duration > 0 ? v.duration : 0
    start = 0
    end = duration
    renderPreview()
  }

  function setStart(val: number): void {
    start = Math.max(0, Math.min(val, Math.max(0, end - 0.2)))
    if (videoEl) {
      videoEl.currentTime = start
    }
  }

  function setEnd(val: number): void {
    end = Math.max(Math.min(duration, start + 0.2), Math.min(val, duration))
    if (videoEl && videoEl.currentTime > end) {
      videoEl.currentTime = start
    }
  }

  function formatTime(sec: number): string {
    const s = Math.max(0, sec)
    const m = Math.floor(s / 60)
    const rem = (s % 60).toFixed(1).padStart(4, '0')
    return `${m}:${rem}`
  }

  async function browserFallbackEdit(opts: VideoEditOptions): Promise<File> {
    const v = videoEl
    if (!v) throw new Error('Video not loaded')
    if (typeof MediaRecorder === 'undefined') {
      throw new Error('Install ffmpeg to edit videos on this system.')
    }
    const maxDim = 1280
    const scale = Math.min(1, maxDim / Math.max(outputDims.width, outputDims.height))
    const w = Math.max(2, Math.round((outputDims.width * scale) / 2) * 2)
    const h = Math.max(2, Math.round((outputDims.height * scale) / 2) * 2)
    const canvas = document.createElement('canvas')
    canvas.width = w
    canvas.height = h
    const ctx = canvas.getContext('2d')
    if (!ctx) throw new Error('Canvas unavailable')

    const mimeCandidates = ['video/mp4', 'video/webm;codecs=vp9,opus', 'video/webm;codecs=vp8,opus', 'video/webm']
    const mimeType = mimeCandidates.find((m) => MediaRecorder.isTypeSupported(m)) ?? 'video/webm'

    const stream = canvas.captureStream(30)
    if (!opts.mute && 'captureStream' in v) {
      try {
        const mediaStream = (v as HTMLVideoElement & { captureStream(): MediaStream }).captureStream()
        for (const track of mediaStream.getAudioTracks()) stream.addTrack(track)
      } catch {
        // Ignore if audio capture isn't available.
      }
    }

    const chunks: Blob[] = []
    const recorder = new MediaRecorder(stream, { mimeType, videoBitsPerSecond: 2_500_000 })
    recorder.ondataavailable = (e) => {
      if (e.data.size > 0) chunks.push(e.data)
    }

    const done = new Promise<Blob>((resolve, reject) => {
      recorder.onstop = () => resolve(new Blob(chunks, { type: mimeType }))
      recorder.onerror = () => reject(new Error('Browser video recording failed'))
    })

    v.pause()
    v.muted = opts.mute
    v.currentTime = opts.start
    await new Promise<void>((res) => {
      const onSeeked = () => {
        v.removeEventListener('seeked', onSeeked)
        res()
      }
      v.addEventListener('seeked', onSeeked)
    })

    recorder.start(200)
    await v.play()
    await new Promise<void>((resolve) => {
      const step = () => {
        drawFrameToCanvas(ctx, w, h, v)
        if (v.currentTime >= opts.end || v.ended) {
          v.pause()
          recorder.stop()
          resolve()
          return
        }
        const pct = Math.min(99, Math.round(((v.currentTime - opts.start) / Math.max(0.1, opts.end - opts.start)) * 100))
        status = `Recording edited clip… ${pct}%`
        requestAnimationFrame(step)
      }
      requestAnimationFrame(step)
    })

    const blob = await done
    const ext = mimeType.includes('mp4') ? 'mp4' : 'webm'
    const base = file.name.replace(/\.[^.]+$/, '') || 'video'
    return new File([blob], `${base}-edited.${ext}`, { type: blob.type })
  }

  async function apply(): Promise<void> {
    if (busy || !hasChanges) return
    playing = false
    busy = true
    error = ''
    status = 'Processing video…'
    abortCtrl = new AbortController()
    const opts: VideoEditOptions = {
      start,
      end,
      rotate,
      crop,
      mute,
    }
    try {
      let edited = await editVideoOnBackend(file, opts, abortCtrl.signal)
      if (!edited) {
        status = 'Encoding in browser…'
        edited = await browserFallbackEdit(opts)
      }
      onApply(edited)
    } catch (err) {
      if ((err as Error)?.name !== 'AbortError') {
        error = err instanceof Error ? err.message : String(err)
      }
    } finally {
      busy = false
      status = ''
      abortCtrl = null
    }
  }
</script>

<div class="backdrop" role="presentation">
  <div
    class="modal"
    use:dialogFocus
    role="dialog"
    aria-modal="true"
    aria-label="Edit video"
    tabindex="-1"
    onkeydown={(e) => {
      if (e.key !== 'Escape' || e.isComposing) return
      e.preventDefault()
      e.stopPropagation()
      if (!busy) onClose()
    }}
  >
    <header>
      <h3>Edit video</h3>
      <button type="button" class="close-btn" aria-label="Close" disabled={busy} onclick={onClose}>✕</button>
    </header>

    <!-- Hidden source video used for decoding frames -->
    <!-- svelte-ignore a11y_media_has_caption -->
    <video
      hidden
      bind:this={videoEl}
      src={objectUrl}
      preload="auto"
      playsinline
      onloadeddata={handleLoaded}
      onseeked={renderPreview}
    ></video>

    <div class="body">
      <div class="stage">
        <canvas bind:this={previewCanvas}></canvas>
        {#if videoWidth && videoHeight}
          <span class="dims-badge">{outputDims.width} × {outputDims.height}</span>
        {/if}
      </div>

      <div class="tools">
        {#if duration > 0}
          <div class="field">
            <div class="row">
              <span class="label">Trim ({formatTime(end - start)})</span>
              <button type="button" class="btn small" disabled={busy} onclick={() => (playing = !playing)}>
                {playing ? 'Pause' : 'Play'}
              </button>
            </div>
            <label class="trim-row">
              <span>Start {formatTime(start)}</span>
              <input type="range" min="0" max={Math.max(0.2, duration - 0.2)} step="0.1" disabled={busy}
                value={start} oninput={(e) => setStart(Number(e.currentTarget.value))} />
            </label>
            <label class="trim-row">
              <span>End {formatTime(end)}</span>
              <input type="range" min="0.2" max={duration} step="0.1" disabled={busy}
                value={end} oninput={(e) => setEnd(Number(e.currentTarget.value))} />
            </label>
          </div>
        {/if}

        <div class="field">
          <span class="label">Crop</span>
          <div class="segments" role="group" aria-label="Crop aspect ratio">
            {#each CROPS as preset (preset.id)}
              <button type="button" class:selected={crop === preset.id} aria-pressed={crop === preset.id}
                disabled={busy} onclick={() => (crop = preset.id)}>{preset.label}</button>
            {/each}
          </div>
        </div>

        <div class="field">
          <span class="label">Orientation</span>
          <div class="row">
            <button type="button" class="btn small" disabled={busy}
              onclick={() => (rotate = ((rotate + 90) % 360) as 0 | 90 | 180 | 270)}>
              Rotate 90° ({rotate}°)
            </button>
          </div>
        </div>

        <label class="check">
          <input type="checkbox" bind:checked={mute} disabled={busy} />
          Remove audio (mute)
        </label>
      </div>
    </div>

    {#if error}<p class="error" role="alert">{error}</p>{/if}

    <footer>
      <button type="button" class="btn ghost" disabled={busy} onclick={onClose}>Cancel</button>
      <button type="button" class="btn primary" disabled={busy || !hasChanges} onclick={apply}>
        {busy ? (status || 'Processing…') : 'Apply edit'}
      </button>
    </footer>
  </div>
</div>

<style>
  .backdrop {
    position: fixed; inset: var(--titlebar-height) 0 0; z-index: 120; padding: 10px;
    display: flex; align-items: center; justify-content: center; background: rgb(0 0 0 / 64%);
  }
  .modal {
    display: flex; flex-direction: column; width: 100%; max-width: 680px; max-height: 100%; overflow: hidden;
    background: var(--bg-panel); border: 1px solid var(--border-strong); border-radius: var(--radius-md);
    box-shadow: 0 18px 40px rgb(0 0 0 / 55%); outline: none;
  }
  header { display: flex; align-items: center; justify-content: space-between; padding: 12px 16px; border-bottom: 1px solid var(--border-subtle); }
  h3 { margin: 0; font-size: 14.5px; font-weight: 600; color: var(--text-primary); }
  .close-btn { width: 28px; height: 28px; border-radius: 6px; color: var(--text-secondary); }
  .close-btn:hover:not(:disabled) { background: var(--bg-hover); color: var(--text-primary); }
  .body { display: flex; gap: 18px; min-height: 0; padding: 16px; overflow-y: auto; align-items: flex-start; }
  .stage {
    position: relative; flex: none; width: min(360px, 48vw); min-height: 220px; max-height: 340px;
    display: flex; align-items: center; justify-content: center;
    background: #0d1114; border: 1px solid var(--border-strong); border-radius: var(--radius-md); overflow: hidden;
  }
  canvas { display: block; max-width: 100%; max-height: 320px; width: auto; height: auto; }
  .dims-badge {
    position: absolute; bottom: 8px; right: 8px; padding: 2px 7px; border-radius: 999px;
    background: rgb(0 0 0 / 72%); color: #fff; font-size: 11px; font-weight: 500;
  }
  .tools { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 14px; }
  .field { display: flex; flex-direction: column; gap: 6px; }
  .label { font-size: 12px; font-weight: 600; color: var(--text-secondary); }
  .row { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
  .trim-row { display: flex; align-items: center; gap: 8px; font-size: 11.5px; color: var(--text-secondary); }
  .trim-row span { width: 72px; flex: none; }
  .trim-row input[type='range'] { flex: 1; min-width: 0; accent-color: var(--accent); }
  .segments { display: grid; grid-template-columns: repeat(3, 1fr); gap: 4px; }
  .segments button {
    padding: 6px 4px; border: 1px solid var(--border-subtle); border-radius: var(--radius-sm);
    font-size: 12.5px; color: var(--text-primary); background: var(--bg-elevated);
  }
  .segments button:hover:not(:disabled) { background: var(--bg-hover); }
  .segments button.selected { border-color: var(--accent); box-shadow: inset 0 0 0 1px var(--accent); font-weight: 600; }
  .check { display: flex; align-items: center; gap: 8px; font-size: 13px; color: var(--text-primary); }
  .btn {
    padding: 7px 14px; border-radius: var(--radius-sm); font-size: 12.5px; font-weight: 600;
    color: var(--text-primary); background: var(--bg-elevated); border: 1px solid var(--border-subtle);
  }
  .btn.small { padding: 5px 10px; }
  .btn:hover:not(:disabled) { background: var(--bg-hover); }
  .btn.ghost { background: transparent; border-color: transparent; color: var(--text-secondary); }
  .btn.primary { background: var(--accent); border-color: transparent; color: var(--on-accent); }
  .btn.primary:hover:not(:disabled) { background: var(--accent-hover); }
  button:disabled { opacity: 0.45; cursor: default; }
  .error { margin: 0; padding: 0 16px 10px; font-size: 12.5px; color: var(--danger); }
  footer { display: flex; justify-content: flex-end; gap: 8px; padding: 12px 16px; border-top: 1px solid var(--border-subtle); }
</style>
