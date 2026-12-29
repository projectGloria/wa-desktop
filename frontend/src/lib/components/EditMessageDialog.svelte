<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import type { store } from '../../../wailsjs/go/models'
  import { editMessage, getSelfJID } from '../api/wa'
  import { chatsStore } from '../stores/chats.svelte'

  let { message, onClose }: { message: store.Message; onClose: () => void } = $props()
  let dialog: HTMLDialogElement
  let input: HTMLTextAreaElement
  let text = $state(untrack(() => message.body))
  let saving = $state(false)
  let error = $state('')
  let isMediaCaption = $derived(message.type !== 'text')
  let disabled = $derived(saving || (!isMediaCaption && !text.trim()) || text.trim() === message.body)

  onMount(() => {
    const node = dialog
    node.showModal()
    input.focus()
    input.setSelectionRange(text.length, text.length)
    return () => node.close()
  })

  async function save() {
    if (disabled) return
    saving = true
    error = ''
    try {
      const owner = chatsStore.selfJID || await getSelfJID()
      await editMessage(message.chatId, message.id, text.trim(), owner)
      onClose()
    } catch (err) {
      error = err instanceof Error ? err.message : String(err)
    } finally {
      saving = false
    }
  }
</script>

<dialog bind:this={dialog} aria-labelledby="edit-title"
  oncancel={(e) => { e.preventDefault(); if (!saving) onClose() }}
  onkeydown={(e) => e.stopPropagation()}>
  <h2 id="edit-title">{isMediaCaption ? 'Edit caption' : 'Edit message'}</h2>
  <textarea
    bind:this={input}
    bind:value={text}
    rows="5"
    aria-label={isMediaCaption ? 'Caption' : 'Message text'}
    placeholder={isMediaCaption ? 'Add or edit caption (leave empty to remove)' : ''}
    readonly={saving}
    onkeydown={(e) => {
      if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
        e.preventDefault()
        void save()
      }
    }}></textarea>
  {#if error}<p role="alert">{error}</p>{/if}
  <footer>
    <button disabled={saving} onclick={onClose}>Cancel</button>
    <button class="save" {disabled} onclick={save}>{saving ? 'Saving…' : 'Save changes'}</button>
  </footer>
</dialog>

<style>
  dialog {
    margin: auto;
    width: min(460px, 92vw);
    padding: 22px;
    border: 1px solid var(--border-strong);
    border-radius: 14px;
    background: var(--bg-panel);
    color: var(--text-primary);
  }
  dialog::backdrop { background: #0009; }
  h2 { font-size: 18px; margin: 0 0 16px; }
  textarea {
    display: block;
    width: 100%;
    max-height: 48vh;
    resize: vertical;
    padding: 12px;
    background: var(--bg-elevated);
    color: inherit;
    font: inherit;
    line-height: 1.5;
    border: 1px solid var(--border-strong);
    border-radius: 8px;
  }
  textarea:focus { outline: 1px solid var(--accent); }
  p { color: var(--danger); margin-top: 10px; overflow-wrap: anywhere; }
  footer { display: flex; gap: 8px; justify-content: flex-end; margin-top: 18px; }
  button { padding: 9px 16px; border-radius: 20px; color: inherit; }
  button:hover { background: var(--bg-hover); }
  button.save { background: var(--accent); color: white; font-weight: 600; }
  button:disabled { opacity: 0.5; }
</style>
