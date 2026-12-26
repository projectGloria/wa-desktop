<script lang="ts">
  import type { store } from '../../../wailsjs/go/models'
  import { untrack } from 'svelte'
  import { fetchLinkPreview, getCachedLinkPreview, linkThumbUrl, openExternalURL } from '../api/wa'
  import { settingsStore } from '../stores/settings.svelte'

  interface Props {
    url: string
    compact?: boolean
    /** Fetch without asking. Only for links the user typed: fetching reveals their IP to the site. */
    autoLoad?: boolean
    onLoaded?: () => void
  }

  let { url, compact = false, autoLoad = false, onLoaded }: Props = $props()

  function fallbackDomain(raw: string): string {
    try {
      const normalized = raw.toLowerCase().startsWith('www.') ? `https://${raw}` : raw
      return new URL(normalized).hostname.replace(/^www\./, '')
    } catch {
      return raw
    }
  }

  let preview = $state<store.LinkPreview | null>(null)
  let thumbFailed = $state(false)
  let loading = $state(false)
  let failed = $state(false)

  async function load(target: string, useNetwork: boolean): Promise<void> {
    loading = useNetwork
    failed = false
    try {
      const res = await (useNetwork ? fetchLinkPreview(target) : getCachedLinkPreview(target))
      if (res && url === target) {
        preview = res
        onLoaded?.()
      } else if (url === target) {
        failed = useNetwork
      }
    } catch {
      if (url === target) failed = useNetwork
    } finally {
      if (url === target) loading = false
    }
  }

  $effect(() => {
    const target = url
    const useNetwork = autoLoad || settingsStore.linkPreviews
    if (!target) {
      preview = null
      return
    }
    untrack(() => {
      preview = null
      thumbFailed = false
      void load(target, useNetwork)
    })
  })

  let domain = $derived(preview?.domain || fallbackDomain(url))
  let title = $derived(preview?.title || domain)
  let description = $derived(preview?.description || '')
  let siteName = $derived(preview?.siteName || domain)
  let thumbSrc = $derived(
    preview?.hasImage && !thumbFailed ? linkThumbUrl(preview.url || url, preview.fetchedAt) : '',
  )
  // The card takes the shape of the picture, so nothing gets cut off.
  let shape = $derived.by(() => {
    const [w, h] = [preview?.imageWidth ?? 0, preview?.imageHeight ?? 0]
    // Until the size is known, expect a tall picture for Shorts and a wide one otherwise.
    const ratio = w && h ? w / h : /youtube\.com\/shorts\//i.test(url) ? 9 / 16 : 16 / 9
    const kind = ratio < 0.7 ? 'tall' : ratio < 1.2 ? 'square' : 'wide'
    // Profile pictures and logos sit beside the text instead of being blown up.
    const small = w > 0 && w <= 400 && h <= 400 && kind === 'square'
    return { ratio: Math.min(2.6, Math.max(0.5, ratio)), kind, small }
  })
</script>

{#if preview || autoLoad || settingsStore.linkPreviews}
<button
  type="button"
  class="link-card"
  class:compact={compact || (shape.small && thumbSrc !== '')}
  class:composer={compact}
  class:tall={!compact && shape.kind === 'tall'}
  class:square={!compact && shape.kind === 'square'}
  onclick={() => void openExternalURL(url)}
  title={url}
>
  {#if thumbSrc}
    <img
      class="link-thumb"
      style:aspect-ratio={compact || shape.small ? null : shape.ratio}
      src={thumbSrc}
      alt={title}
      loading="lazy"
      decoding="async"
      onload={() => onLoaded?.()}
      onerror={() => {
        thumbFailed = true
        onLoaded?.()
      }}
    />
  {/if}
  <div class="link-meta">
    {#if siteName !== title}
      <div class="link-site">{siteName}</div>
    {/if}
    <div class="link-title">{title}</div>
    {#if description && !compact}
      <div class="link-desc">{description}</div>
    {/if}
    {#if domain !== title && domain !== siteName}
      <div class="link-url">{domain}</div>
    {/if}
  </div>
</button>
{:else}
  <button
    type="button"
    class="load-preview"
    disabled={loading}
    title="Contacts {domain}, which can then see your IP address"
    onclick={(e) => {
      e.stopPropagation()
      void load(url, true)
    }}
  >
    {loading ? 'Loading preview…' : failed ? 'Couldn’t load preview. Try again' : 'Load preview'}
  </button>
{/if}

<style>
  .load-preview {
    margin-top: 4px;
    padding: 2px 4px;
    font-size: 12px;
    color: var(--accent-text);
    cursor: pointer;
  }

  .load-preview:disabled {
    color: var(--text-secondary);
    cursor: default;
  }

  .link-card {
    margin-top: 4px;
    width: 100%;
    /* Fills the bubble without a long title widening it. */
    contain: inline-size;
    display: flex;
    flex-direction: column;
    text-align: left;
    border-radius: 7px;
    overflow: hidden;
    background-color: var(--tint);
    border: 1px solid var(--tint);
    cursor: pointer;
    transition: background-color 120ms ease;
  }

  .link-card:hover {
    background-color: var(--tint-strong);
  }

  .link-card.compact {
    flex-direction: row;
    align-items: center;
  }

  .link-card.composer {
    margin-top: 0;
  }

  .link-thumb {
    width: 100%;
    max-height: 196px;
    object-fit: cover;
    display: block;
    background-color: var(--tint-strong);
  }

  .link-card.tall .link-thumb {
    max-height: 300px;
  }

  .link-card.compact .link-thumb {
    width: 64px;
    height: 64px;
    flex-shrink: 0;
  }

  .link-card.compact:not(.composer) .link-thumb {
    align-self: flex-start;
    width: 72px;
    height: 72px;
    margin: 10px 0 10px 10px;
    border-radius: 6px;
  }

  .link-meta {
    padding: 7px 9px;
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }

  .link-site {
    font-size: 11px;
    font-weight: 600;
    color: var(--accent-text);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .link-title {
    font-size: 13px;
    font-weight: 600;
    color: var(--text-primary);
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }

  .link-desc {
    font-size: 12px;
    color: var(--text-secondary);
    display: -webkit-box;
    -webkit-line-clamp: 3;
    line-clamp: 3;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }

  .link-url {
    font-size: 11px;
    color: var(--text-muted);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
</style>
