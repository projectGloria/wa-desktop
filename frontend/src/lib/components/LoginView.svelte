<script lang="ts">
  import { connection } from '../stores/connection.svelte'
</script>

<section class="login-card">
  <h1>Link wa-desktop</h1>
  <p class="subtitle">Scan this QR code with WhatsApp on your phone to sign in.</p>

  {#if connection.status.error}
    <p class="banner-error">{connection.status.error}</p>
  {/if}

  <div class="qr-box">
    {#if connection.qr.event === 'code' && connection.qr.svg}
      <div class="qr-svg" aria-label="WhatsApp login QR code">
        <img
          class="qr-img"
          src={'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(connection.qr.svg)}
          alt="WhatsApp login QR code"
        />
      </div>
    {:else if connection.qr.event === 'timeout' || connection.qr.event === 'error'}
      <div class="qr-state">
        <p>{connection.qr.error || 'QR code expired.'}</p>
        <button
          type="button"
          class="btn-primary"
          disabled={connection.busy}
          onclick={() => connection.requestNewQR()}
        >
          {connection.busy ? 'Generating…' : 'Generate new QR'}
        </button>
      </div>
    {:else if connection.qr.event === 'success'}
      <div class="qr-state">
        <p>Device linked. Finishing connection…</p>
      </div>
    {:else if connection.status.error}
      <div class="qr-state">
        <button
          type="button"
          class="btn-primary"
          disabled={connection.busy}
          onclick={() => connection.requestNewQR()}
        >
          {connection.busy ? 'Generating…' : 'Show QR code'}
        </button>
      </div>
    {:else}
      <div class="qr-state">
        <span class="spinner" aria-hidden="true"></span>
        <p>Generating QR code…</p>
      </div>
    {/if}
  </div>

  {#if connection.actionError}
    <p class="banner-error">{connection.actionError}</p>
  {/if}

  <ol class="steps">
    <li>Open WhatsApp on your phone</li>
    <li>Go to <strong>Settings → Linked devices</strong></li>
    <li>Tap <strong>Link a device</strong> and point your camera here</li>
  </ol>
</section>

<style>
  .login-card {
    width: 100%;
    max-width: 380px;
    margin: auto;
    padding: 28px;
    border-radius: var(--radius-md);
    background-color: var(--bg-panel);
    border: 1px solid var(--border-subtle);
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    gap: 16px;
  }

  h1 {
    margin: 0;
    font-size: 20px;
    font-weight: 600;
    color: var(--text-primary);
  }

  .subtitle {
    margin: -8px 0 0;
    font-size: 13px;
    color: var(--text-secondary);
  }

  .qr-box {
    width: 248px;
    height: 248px;
    border-radius: var(--radius-md);
    background-color: var(--bg-elevated);
    border: 1px solid var(--border-strong);
    display: flex;
    align-items: center;
    justify-content: center;
    overflow: hidden;
  }

  .qr-svg {
    width: 100%;
    height: 100%;
    background-color: #ffffff;
    padding: 8px;
  }

  .qr-svg :global(svg),
  .qr-img {
    width: 100%;
    height: 100%;
    display: block;
  }

  .qr-state {
    padding: 20px;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 12px;
    color: var(--text-secondary);
    font-size: 13px;
  }

  .qr-state p {
    margin: 0;
  }

  .spinner {
    width: 24px;
    height: 24px;
    border: 2px solid var(--border-strong);
    border-top-color: var(--accent);
    border-radius: 50%;
    animation: spin 0.8s linear infinite;
  }

  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }

  .btn-primary {
    padding: 8px 16px;
    border-radius: var(--radius-sm);
    background-color: var(--accent);
    color: var(--on-accent);
    font-weight: 600;
    font-size: 13px;
    transition: background-color 120ms ease;
  }

  .btn-primary:hover:not(:disabled) {
    background-color: var(--accent-hover);
  }

  .btn-primary:disabled {
    opacity: 0.6;
    cursor: default;
  }

  .banner-error {
    margin: 0;
    width: 100%;
    padding: 8px 10px;
    border-radius: var(--radius-sm);
    background-color: rgba(241, 92, 109, 0.12);
    border: 1px solid rgba(241, 92, 109, 0.35);
    color: var(--danger);
    font-size: 12px;
  }

  .steps {
    margin: 0;
    padding-left: 18px;
    text-align: left;
    font-size: 12.5px;
    color: var(--text-secondary);
    display: flex;
    flex-direction: column;
    gap: 6px;
    width: 100%;
  }

  .steps strong {
    color: var(--text-primary);
    font-weight: 500;
  }
</style>
