<script lang="ts">
  import { EMOJI_GROUPS, type Emoji } from '../utils/emoji'

  interface Props {
    onPick: (emoji: string) => void
    onClose: () => void
  }

  let { onPick, onClose }: Props = $props()

  const RECENT_KEY = 'wa-desktop:recent-emojis'
  const MAX_RECENT = 24
  const known = new Map(EMOJI_GROUPS.flatMap((g) => g.emojis).map((e) => [e[0], e]))

  function loadRecent(): Emoji[] {
    try {
      const saved: unknown = JSON.parse(localStorage.getItem(RECENT_KEY) ?? '[]')
      if (!Array.isArray(saved)) return []
      return saved.map((char) => known.get(char)).filter((e) => e !== undefined).slice(0, MAX_RECENT)
    } catch {
      return []
    }
  }

  // The recent row stays put while the picker is open, so buttons don't move under the pointer.
  const recent = loadRecent()
  let used = recent.map((e) => e[0])
  let query = $state('')
  let grid = $state<HTMLDivElement>()

  const groups = [...(recent.length ? [{ name: 'Recent', emojis: recent }] : []), ...EMOJI_GROUPS]
  let words = $derived(query.trim().toLowerCase().split(/\s+/).filter(Boolean))
  let shown = $derived.by(() => {
    if (words.length === 0) return groups
    const emojis = [...known.values()].filter(([, keywords]) => {
      const parts = keywords.split(' ')
      return words.every((word) => parts.some((part) => part.startsWith(word)))
    })
    return emojis.length ? [{ name: 'Results', emojis }] : []
  })

  function pick(char: string): void {
    used = [char, ...used.filter((c) => c !== char)].slice(0, MAX_RECENT)
    try {
      localStorage.setItem(RECENT_KEY, JSON.stringify(used))
    } catch {
      // Recents are a convenience; picking still works without storage.
    }
    onPick(char)
  }

  function showGroup(index: number): void {
    const section = grid?.children[index] as HTMLElement | undefined
    if (grid && section) grid.scrollTop = section.offsetTop
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<section
  class="emoji-picker"
  aria-label="Emoji picker"
  onkeydown={(e) => {
    if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      onClose()
    }
  }}
>
  <header>
    <input
      type="search"
      placeholder="Search emoji"
      aria-label="Search emoji"
      bind:value={query}
      onkeydown={(e) => {
        const first = shown[0]?.emojis[0]
        if (e.key === 'Enter' && !e.isComposing && words.length && first) {
          e.preventDefault()
          pick(first[0])
        }
      }}
    />
    <button type="button" class="close" aria-label="Close emoji picker" onclick={onClose}>×</button>
  </header>

  {#if words.length === 0}
    <nav aria-label="Emoji categories">
      {#each groups as group, i (group.name)}
        <button type="button" title={group.name} aria-label={group.name}
          onmousedown={(e) => e.preventDefault()} onclick={() => showGroup(i)}>
          {group.name === 'Recent' ? '🕘' : group.emojis[0][0]}
        </button>
      {/each}
    </nav>
  {/if}

  <div class="groups" bind:this={grid}>
    {#each shown as group (group.name)}
      <div class="group">
        <h3>{group.name}</h3>
        <div class="grid">
          {#each group.emojis as [char, keywords] (char)}
            <!-- Keeping focus where it is leaves the cursor in the message. -->
            <button type="button" title={keywords} aria-label={keywords}
              onmousedown={(e) => e.preventDefault()} onclick={() => pick(char)}>{char}</button>
          {/each}
        </div>
      </div>
    {:else}
      <p>No emoji found.</p>
    {/each}
  </div>
</section>

<style>
  .emoji-picker { display: flex; flex-direction: column; gap: 6px; padding: 2px 4px; }
  header { display: flex; align-items: center; gap: 8px; }
  input {
    flex: 1;
    min-width: 0;
    height: 32px;
    padding: 0 10px;
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-sm);
    background: var(--bg-elevated);
    color: var(--text-primary);
    font: inherit;
    font-size: 13px;
    outline: none;
    transition: border-color 120ms ease;
  }
  input:focus { border-color: var(--accent); }
  input::placeholder { color: var(--text-muted); }
  input::-webkit-search-cancel-button { display: none; }
  .close { width: 24px; height: 24px; border-radius: 50%; color: var(--text-secondary); font-size: 16px; line-height: 1; }
  .close:hover { background: var(--bg-hover); color: var(--text-primary); }
  nav { display: flex; gap: 2px; padding-bottom: 4px; border-bottom: 1px solid var(--border-subtle); }
  nav button { flex: 1; height: 28px; border-radius: var(--radius-sm); font-size: 16px; opacity: 0.7; transition: background-color 120ms ease, opacity 120ms ease; }
  nav button:hover, nav button:focus-visible { background: var(--bg-hover); opacity: 1; }
  .groups { position: relative; height: min(220px, 32vh); overflow-y: auto; }
  h3 { margin: 6px 0 2px; font-size: 11.5px; font-weight: 600; color: var(--text-secondary); }
  .grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(36px, 1fr)); }
  .grid button { height: 36px; border-radius: var(--radius-sm); font-size: 21px; line-height: 1; transition: background-color 120ms ease; }
  .grid button:hover { background: var(--bg-hover); }
  .grid button:active { background: var(--tint-strong); }
  p { margin: 16px 0; text-align: center; font-size: 13px; color: var(--text-secondary); }
</style>
