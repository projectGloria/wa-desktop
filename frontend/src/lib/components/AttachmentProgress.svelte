<script lang="ts">
  import type { AttachmentTransfer } from '../stores/chats.svelte'
  let { transfer }: { transfer: AttachmentTransfer } = $props()
  let label = $derived(
    transfer.phase === 'failed' ? transfer.error :
    transfer.phase === 'ready' ? 'Uploaded. Ready to send.' :
    transfer.phase === 'sending' ? 'Sending message' :
    transfer.phase === 'preparing' ? 'Preparing upload' :
    transfer.percent === 100 ? 'Waiting for upload confirmation' :
    `Uploading ${transfer.percent}%`
  )
</script>

{#if transfer.phase === 'failed'}
  <span role="alert">{label}</span>
{:else}
  <label>
    {label}
    <progress max="100" value={transfer.percent}></progress>
  </label>
{/if}

<style>
  label { display: grid; gap: 4px; font-size: 13px; color: var(--text-secondary); }
  progress { width: 100%; accent-color: var(--accent); }
</style>
