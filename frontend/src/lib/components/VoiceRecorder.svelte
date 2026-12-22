<script lang="ts">
  import { onMount, tick } from 'svelte'
  import Recorder from 'opus-recorder'
  import encoderPath from 'opus-recorder/dist/encoderWorker.min.js?url'
  import { uploadMediaFile } from '../api/wa'
  import { chatsStore } from '../stores/chats.svelte'

  let { chatId, online, onClose }: { chatId: string; online: boolean; onClose: () => void } = $props()
  type Phase = 'opening' | 'recording' | 'paused' | 'finishing' | 'preview' | 'sending' | 'error'
  let phase = $state<Phase>('opening')
  let seconds = $state(0)
  let position = $state(0)
  let playing = $state(false)
  let issue = $state('')
  let url = $state('')
  let player = $state<HTMLAudioElement>(null!)
  let primary = $state<HTMLButtonElement>(null!)
  let file: File | null = null
  let recorder: Recorder | null = null
  let stream: MediaStream | null = null
  let context: AudioContext | null = null
  let timer: ReturnType<typeof setInterval>
  let finishTimer: ReturnType<typeof setTimeout>
  let alive = true
  let segmentStart = 0
  let recordedSeconds = 0
  const count = 64
  let history: number[] = []
  let bars = $state<number[]>(Array(count).fill(0))
  let reviewing = $derived(phase === 'preview' || phase === 'sending')
  const titles: Record<Phase, string> = {
    opening: 'Opening microphone', recording: 'Recording', paused: 'Recording paused',
    finishing: 'Preparing preview', preview: 'Voice preview', sending: 'Sending voice message',
    error: 'Recording unavailable',
  }

  function clock(value: number) {
    const whole = Math.floor(Number.isFinite(value) ? value : 0)
    return Math.floor(whole / 60) + ':' + String(whole % 60).padStart(2, '0')
  }

  function releaseMic() {
    clearInterval(timer)
    clearTimeout(finishTimer)
    stream?.getTracks().forEach(track => { track.onended = null; track.stop() })
    stream = null
    const old = recorder
    recorder = null
    if (old) void old.close().catch(() => {})
    if (context && context.state !== 'closed') void context.close().catch(() => {})
    context = null
  }

  function releasePreview() {
    player?.pause()
    if (url) URL.revokeObjectURL(url)
    url = ''
    file = null
    position = 0
    playing = false
  }

  function fail(message: string) {
    releaseMic()
    if (!alive) return
    issue = message
    phase = 'error'
  }

  function finishPreview(bytes: Uint8Array<ArrayBuffer>) {
    if (!alive || !recorder || phase !== 'finishing') return
    const encodedSeconds = recorder.encodedSamplePosition / 48000
    releaseMic()
    if (!bytes.length) { fail('No audio was captured. Try recording again.'); return }
    if (encodedSeconds > 0) seconds = encodedSeconds
    file = new File([bytes], 'voice.ogg', {type: 'audio/ogg; codecs=opus'})
    url = URL.createObjectURL(file)
    // Fit the whole take into the preview, retaining peaks within each time bin.
    bars = Array.from({length: count}, (_, index) => {
      const start = Math.floor(index * history.length / count)
      const end = Math.max(start + 1, Math.floor((index + 1) * history.length / count))
      let peak = 0
      for (let i = start; i < end; i++) peak = Math.max(peak, history[i] ?? 0)
      return peak
    })
    phase = 'preview'
    void tick().then(() => primary?.focus())
  }

  async function start() {
    releaseMic()
    releasePreview()
    issue = ''
    phase = 'opening'
    seconds = recordedSeconds = 0
    history = []
    bars = Array(count).fill(0)
    try {
      const mic = await navigator.mediaDevices.getUserMedia({audio: true})
      if (!alive) { mic.getTracks().forEach(track => track.stop()); return }
      stream = mic
      const ctx = new AudioContext()
      context = ctx
      const source = ctx.createMediaStreamSource(mic)
      const analyser = ctx.createAnalyser()
      analyser.fftSize = 2048
      source.connect(analyser)
      const samples = new Float32Array(analyser.fftSize)
      const current = new Recorder({encoderPath, encoderApplication: 2048, encoderBitRate: 24000, sourceNode: source})
      recorder = current
      current.ondataavailable = finishPreview
      await current.start()
      if (!alive || recorder !== current) return
      phase = 'recording'
      segmentStart = performance.now()
      const track = mic.getAudioTracks()[0]
      if (track) track.onended = stop
      timer = setInterval(() => {
        if (phase !== 'recording') return
        seconds = recordedSeconds + (performance.now() - segmentStart) / 1000
        analyser.getFloatTimeDomainData(samples)
        let energy = 0
        for (const sample of samples) energy += sample * sample
        const peak = Math.min(1, Math.sqrt(energy / samples.length) * 5)
        history.push(peak)
        bars = [...bars.slice(1), peak]
      }, 75)
      await tick()
      primary?.focus()
    } catch (err) {
      const denied = err instanceof DOMException && err.name === 'NotAllowedError'
      fail(denied ? 'Allow microphone access to record a voice message.' : 'Could not open the microphone. Check your input device and try again.')
    }
  }

  function toggleRecording() {
    if (phase === 'recording') {
      recordedSeconds += (performance.now() - segmentStart) / 1000
      seconds = recordedSeconds
      void recorder?.pause()
      phase = 'paused'
    } else if (phase === 'paused') {
      recorder?.resume()
      segmentStart = performance.now()
      phase = 'recording'
    }
  }

  function stop() {
    if (phase !== 'recording' && phase !== 'paused') return
    if (phase === 'recording') seconds = recordedSeconds + (performance.now() - segmentStart) / 1000
    phase = 'finishing'
    clearInterval(timer)
    finishTimer = setTimeout(() => fail('Could not finish this recording. Try recording again.'), 10000)
    void recorder?.stop().catch(() => fail('Could not finish this recording. Try recording again.'))
  }

  async function togglePlayback() {
    if (!player.paused) { player.pause(); return }
    try {
      if (player.ended) player.currentTime = 0
      await player.play()
    } catch { issue = 'Could not play the recording on this device.' }
  }

  async function send() {
    if (!file || phase !== 'preview' || !online || chatId !== chatsStore.activeChatId) return
    player.pause()
    const reply = chatsStore.replyTo
    phase = 'sending'
    issue = ''
    try {
      await uploadMediaFile(chatId, file, '', reply?.id ?? '', 'voice')
      if (!alive) return
      if (chatsStore.replyTo === reply) chatsStore.setReplyTo(null)
      onClose()
    } catch (err) {
      if (!alive) return
      issue = err instanceof Error ? err.message : String(err)
      phase = 'preview'
    }
  }

  onMount(() => {
    void start()
    return () => { alive = false; releaseMic(); releasePreview() }
  })
</script>

<section class="voice" aria-label="Voice message recorder">
  <div class="heading">
    <span class="status" role="status"><i class:live={phase === 'recording'}></i>{titles[phase]}</span>
    <span class="clock">{#if reviewing}{clock(position)} <span>/</span> {/if}{clock(seconds)}</span>
  </div>

  <div class="track">
    {#if reviewing}
      <button class="round" bind:this={primary} disabled={phase === 'sending'} onclick={togglePlayback}
        aria-label={playing ? 'Pause preview' : 'Play preview'} title={playing ? 'Pause preview' : 'Play preview'}>
        <svg viewBox="0 0 24 24" aria-hidden="true">
          {#if playing}<path d="M7 5h4v14H7zm6 0h4v14h-4z"/>{:else}<path d="M7 4.8v14.4L19 12z"/>{/if}
        </svg>
      </button>
      <audio bind:this={player} src={url} preload="auto" onplay={() => playing = true} onpause={() => playing = false}
        onloadedmetadata={() => { if (Number.isFinite(player.duration) && player.duration > 0) seconds = player.duration }}
        ontimeupdate={() => position = player.currentTime} onended={() => { playing = false; position = seconds }}></audio>
    {:else if phase === 'recording' || phase === 'paused'}
      <button class="round" bind:this={primary} onclick={toggleRecording}
        aria-label={phase === 'paused' ? 'Resume recording' : 'Pause recording'} title={phase === 'paused' ? 'Resume recording' : 'Pause recording'}>
        <svg viewBox="0 0 24 24" aria-hidden="true">
          {#if phase === 'paused'}<path d="M7 4.8v14.4L19 12z"/>{:else}<path d="M7 5h4v14H7zm6 0h4v14h-4z"/>{/if}
        </svg>
      </button>
    {/if}
    <div class="wave" class:reviewing>
      {#each bars as amplitude, i}
        <i class:played={reviewing && seconds > 0 && (i + 0.5) / count <= position / seconds}
          style:height={(3 + amplitude * 31) + 'px'}></i>
      {/each}
      {#if reviewing}
        <input type="range" aria-label="Seek voice preview" aria-valuetext={clock(position) + ' of ' + clock(seconds)}
          min="0" max={seconds} step="0.01" value={position} disabled={phase === 'sending'}
          oninput={(e) => { position = e.currentTarget.valueAsNumber; player.currentTime = position }} />
      {/if}
    </div>
  </div>

  {#if issue}<p role="alert">{issue}</p>{/if}
  <div class="actions">
    <button class="quiet" onclick={onClose} disabled={phase === 'sending'}>Discard</button>
    {#if phase === 'preview' || phase === 'error'}
      <button onclick={start}>Record again</button>
    {/if}
    {#if phase === 'recording' || phase === 'paused'}
      <button class="action" onclick={stop}><span class="stop"></span>Stop &amp; review</button>
    {:else if reviewing}
      <button class="action" onclick={send} disabled={!online || phase === 'sending'}>
        {phase === 'sending' ? 'Sending...' : 'Send voice message'}
      </button>
    {/if}
  </div>
</section>

<style>
  .voice { display: grid; gap: 9px; padding: 12px 14px; border-radius: 12px; border: 1px solid var(--border-strong); background: var(--bg-elevated); color: var(--text-primary); }
  .heading, .track, .actions, .status { display: flex; align-items: center; }
  .heading { justify-content: space-between; gap: 12px; }
  .status { gap: 8px; font-size: 13px; font-weight: 650; }
  .status i { width: 8px; height: 8px; border-radius: 50%; background: var(--accent); }
  .status i.live { background: var(--danger); box-shadow: 0 0 0 4px color-mix(in srgb, var(--danger) 14%, transparent); }
  .clock { font-size: 13px; font-variant-numeric: tabular-nums; }
  .clock span { color: var(--text-muted); }
  .track { gap: 12px; }
  .wave { position: relative; flex: 1; min-width: 0; height: 38px; display: flex; align-items: center; justify-content: space-between; gap: 2px; }
  .wave i { flex: 1; max-width: 6px; min-width: 0; border-radius: 6px; background: var(--accent); }
  .wave.reviewing i { background: var(--text-secondary); }
  .wave i.played { background: var(--accent); }
  .wave input { position: absolute; inset: 0; width: 100%; height: 100%; margin: 0; opacity: 0; cursor: pointer; }
  .wave:focus-within, button:focus-visible { outline: 2px solid var(--accent); outline-offset: 3px; }
  button { cursor: pointer; font: inherit; font-size: 13px; font-weight: 600; border: 1px solid var(--border-strong); border-radius: 7px; background: var(--bg-panel); color: var(--text-primary); padding: 7px 12px; }
  button:hover:enabled { background: var(--bg-hover); }
  button:disabled { opacity: .55; cursor: default; }
  button.round { border-radius: 50%; width: 36px; height: 36px; padding: 8px; display: grid; place-items: center; }
  .round svg { width: 18px; fill: currentColor; }
  .actions { flex-wrap: wrap; gap: 8px; }
  .quiet { margin-right: auto; color: var(--text-secondary); background: transparent; border-color: transparent; }
  .action { display: inline-flex; align-items: center; gap: 7px; background: var(--accent); color: var(--on-accent); border-color: transparent; }
  button.action:hover:enabled { background: var(--accent-hover); }
  .stop { width: 9px; height: 9px; border-radius: 2px; background: currentColor; }
  p { margin: 0; font-size: 13px; color: var(--danger); }
</style>
