import { store } from '../../../wailsjs/go/models'
import {
  clearCustomAvatar as apiClearCustomAvatar,
  deleteMessage as apiDeleteMessage,
  downloadMedia,
  forwardMessage as apiForwardMessage,
  getChat,
  getChats,
  getMessage,
  archivedCount,
  onConnectionStatus,
  getMessages,
  getSelfIDs,
  getSelfJID,
  markChatRead,
  onBackendReady,
  onChatUpdateEvent,
  onContactEvent,
  onMediaEvent,
  onAttachmentProgress,
  prepareAttachment,
  confirmAttachment,
  cancelAttachment,
  onMessageEvent,
  onOpenChatEvent,
  onReactionEvent,
  onReceiptEvent,
  onSyncEvent,
  onTypingEvent,
  openMediaFile,
  sendOwnSticker,
  sendFavoriteSticker,
  sendRecentSticker,
  pickCustomAvatar as apiPickCustomAvatar,
  sendMessage,
  sendReaction as apiSendReaction,
  setActiveChat,
  setChatArchive,
  setChatHidden,
  setChatMute,
  setChatPin,
  setCustomName as apiSetCustomName,
  type MediaEventPayload,
  type OutgoingVideoMeta,
  type ReactionEventPayload,
  type TypingEventPayload,
} from '../api/wa'

import { formatJidLabel } from '../utils/format'

export interface AttachmentTransfer {
  id: string
  chat: string
  file: File
  phase: 'preparing' | 'uploading' | 'ready' | 'sending' | 'failed'
  percent: number
  messageId: string
  confirmed: boolean
  caption: string
  reply: string
  videoMeta?: OutgoingVideoMeta
  error: string
  controller: AbortController
}

const CHAT_PAGE_SIZE = 50
const MSG_PAGE_SIZE = 50
const MAX_PAGE_SIZE = 200 // Backend cap per request
const MAX_JUMP_PAGES = 50

const STATUS_RANK: Record<string, number> = {
  '': 0,
  pending: 0,
  sent: 1,
  delivered: 2,
  read: 3,
  played: 4,
}

function compareChats(a: store.Chat, b: store.Chat): number {
  if (a.pinned !== b.pinned) return b.pinned - a.pinned
  if (a.lastMessageTs !== b.lastMessageTs) return b.lastMessageTs - a.lastMessageTs
  return b.id.localeCompare(a.id)
}

function compareMessages(a: store.Message, b: store.Message): number {
  if (a.timestamp !== b.timestamp) return a.timestamp - b.timestamp
  const seqA = a.seq ?? 0
  const seqB = b.seq ?? 0
  if (seqA !== seqB) return seqA - seqB
  return a.id.localeCompare(b.id)
}

class ChatsStore {
  chats = $state<store.Chat[]>([])
  hasMoreChats = $state(true)
  loadingChats = $state(false)
  selfJID = $state('')
  selfIDs = $state<string[]>([])
  avatarVersions = $state<Record<string, number>>({})

  activeChatId = $state<string | null>(null)
  messages = $state<store.Message[]>([])
  hasMoreMessages = $state(false)
  loadingChat = $state(false)
  loadingOlder = $state(false)

  replyTo = $state<store.Message | null>(null)
  transfers = $state<AttachmentTransfer[]>([])
  previewId = $state<string | null>(null)
  preview = $derived(this.transfers.find(t => t.id === this.previewId))
  pendingAttachment = $derived(this.preview?.file ?? null)
  uploadingMedia = $state(false)
  sendError = $state<string | null>(null)
  mediaErrors = $state<Record<string, string>>({})
  typingByChat = $state<Record<string, string>>({})

  liveMessageSeq = $state(0)
  chatSwitchSeq = $state(0)
  reactionSeq = $state(0)
  jumpTarget = $state<{ messageId: string } | null>(null)
  showArchived = $state(false)
  lastReactedMsgId = ''
  toast = $state<{ text: string; isError?: boolean } | null>(null)

  private toastTimer: ReturnType<typeof setTimeout> | null = null

  private syncDebounce: ReturnType<typeof setTimeout> | null = null
  private typingTimers = new Map<string, ReturnType<typeof setTimeout>>()
  private sendQueues = new Map<string, Promise<void>>()
  private session = 0
  private selectToken = 0
  archiveCount = $state(0)
  private pendingIds = new Set<string>()
  private refreshes = new Map<string, symbol>()
  private changes = new Map<string, symbol>()
  private cursorTs = 0
  private cursorId = ''
  private pendingReload = false
  private pendingLiveChatId: string | null = null

  get activeChat(): store.Chat | null {
    if (!this.activeChatId) return null
    return this.chats.find((c) => c.id === this.activeChatId) ?? null
  }

  get activeTypingLabel(): string {
    if (!this.activeChatId) return ''
    return this.typingByChat[this.activeChatId] ?? ''
  }

  init(): () => void {
    const offProgress = onAttachmentProgress(({ id, percent }) => {
      const transfer = this.transfers.find(t => t.id === id)
      if (transfer && (transfer.phase === 'preparing' || transfer.phase === 'uploading')) {
        transfer.phase = 'uploading'
        transfer.percent = percent
      }
    })
    const offStatus = onConnectionStatus(({ state }) => {
      if (state === 'logged_out') this.reset()
      if (state === 'online') {
        void this.refreshSelfJID()
        void this.reloadChats()
      }
    })
    const offReady = onBackendReady(() => {
      void this.refreshSelfJID()
      void this.reloadChats()
    })
    const offSync = onSyncEvent(() => {
      this.scheduleReload()
    })
    const offContact = onContactEvent(() => {
      this.scheduleReload()
      if (this.activeChatId) {
        void this.refreshActiveMessages()
      }
    })
    const offMsg = onMessageEvent((evt) => {
      void this.handleIncomingMessage(evt.chatId, evt.messageId)
    })
    const offReceipt = onReceiptEvent((evt) => {
      this.handleReceipt(evt.chatId, evt.messageIds, evt.status)
    })
    const offTyping = onTypingEvent((evt) => {
      this.handleTyping(evt)
    })
    const offMedia = onMediaEvent((evt) => {
      this.handleMediaEvent(evt)
    })
    const offOpenChat = onOpenChatEvent((chatId) => {
      void this.selectChat(chatId)
    })
    const offReaction = onReactionEvent((evt) => {
      this.handleReactionEvent(evt)
    })
    const offChatUpdate = onChatUpdateEvent((evt) => {
      if (evt?.chatId) void this.refreshChat(evt.chatId)
    })

    void this.refreshSelfJID()
    void this.reloadChats()

    return () => {
      if (this.syncDebounce) {
        clearTimeout(this.syncDebounce)
        this.syncDebounce = null
      }
      if (this.toastTimer) {
        clearTimeout(this.toastTimer)
        this.toastTimer = null
      }
      for (const timer of this.typingTimers.values()) {
        clearTimeout(timer)
      }
      this.typingTimers.clear()
      offProgress()
      offStatus()
      offReady()
      offSync()
      offContact()
      offMsg()
      offReceipt()
      offTyping()
      offMedia()
      offOpenChat()
      offReaction()
      offChatUpdate()
    }
  }

  reset(): void {
    this.session++
    this.changes.clear()
    this.pendingIds.clear()
    this.sendQueues.clear()
    this.refreshes.clear()
    this.archiveCount = 0
    this.jumpTarget = null
    this.selectToken++
    if (this.toastTimer) {
      clearTimeout(this.toastTimer)
      this.toastTimer = null
    }
    if (this.syncDebounce) {
      clearTimeout(this.syncDebounce)
      this.syncDebounce = null
    }
    for (const timer of this.typingTimers.values()) {
      clearTimeout(timer)
    }
    this.typingTimers.clear()
    this.toast = null
    this.chats = []
    this.hasMoreChats = false
    this.showArchived = false
    this.activeChatId = null
    void setActiveChat('').catch(() => {})
    this.messages = []
    this.hasMoreMessages = false
    this.loadingChat = false
    this.loadingOlder = false
    this.loadingChats = false
    this.pendingReload = false
    this.pendingLiveChatId = null
    this.cursorTs = 0
    this.cursorId = ''
    this.selfJID = ''
    this.selfIDs = []
    this.avatarVersions = {}
    this.replyTo = null
    for (const transfer of [...this.transfers]) this.discardTransfer(transfer)
    this.previewId = null
    this.uploadingMedia = false
    this.sendError = null
    this.mediaErrors = {}
    this.typingByChat = {}
  }

  setReplyTo(msg: store.Message | null): void {
    this.replyTo = msg
  }

  setPendingFile(file: File | null): void {
    if (!this.activeChatId || this.uploadingMedia) return
    this.clearPendingAttachment()
    if (!file) return
    const id = crypto.randomUUID()
    this.transfers.push({
      id, chat: this.activeChatId, file, phase: 'preparing', percent: 0, confirmed: false,
      messageId: '', caption: '', reply: '', error: '', controller: new AbortController(),
    })
    this.previewId = id
    void this.prepareTransfer(this.transfers[this.transfers.length - 1])
  }

  private async prepareTransfer(t: AttachmentTransfer) {
    try {
      t.messageId = await prepareAttachment(t.id, t.chat, t.file, t.controller.signal)
      if (t.controller.signal.aborted) return
      t.phase = 'ready'
      t.percent = 100
      if (t.confirmed) void this.finishTransfer(t)
    } catch (err) {
      if (!t.controller.signal.aborted) {
        t.error = err instanceof Error ? err.message : String(err)
        t.phase = 'failed'
      }
    }
  }

  private async finishTransfer(t: AttachmentTransfer) {
    if (t.phase !== 'ready' || !t.confirmed) return
    t.phase = 'sending'
    try {
      const message = await confirmAttachment(t.id, t.caption, t.reply, t.videoMeta)
      if (t.controller.signal.aborted) return
      if (this.activeChatId === t.chat && !this.messages.some(m => m.id === message.id)) {
        this.messages = [...this.messages, message]
      }
      this.transfers = this.transfers.filter(other => other.id !== t.id)
    } catch (err) {
      t.error = err instanceof Error ? err.message : String(err)
      t.phase = 'failed'
    }
  }

  retryTransfer(t: AttachmentTransfer): void {
    if (t.chat !== this.activeChatId || t.phase !== 'failed') return
    t.controller.abort()
    void cancelAttachment(t.id).catch(() => {})
    const reviewing = this.previewId === t.id
    t.id = crypto.randomUUID()
    t.controller = new AbortController()
    t.messageId = ''
    t.error = ''
    t.phase = 'preparing'
    t.percent = 0
    if (reviewing) this.previewId = t.id
    void this.prepareTransfer(t)
  }

  discardTransfer(t: AttachmentTransfer) {
    t.controller.abort()
    void cancelAttachment(t.id).catch(() => {})
    this.transfers = this.transfers.filter(other => other.id !== t.id)
  }

  clearPendingAttachment(): void {
    if (this.preview) this.discardTransfer(this.preview)
    this.previewId = null
    this.sendError = null
  }

  private scheduleReload(): void {
    if (this.syncDebounce) clearTimeout(this.syncDebounce)
    this.syncDebounce = setTimeout(() => {
      this.syncDebounce = null
      void this.reloadChats()
      if (this.activeChatId && this.messages.length === 0) {
        void this.selectChat(this.activeChatId)
      }
    }, 150)
  }

  async reloadChats(): Promise<void> {
    if (this.loadingChats) {
      this.pendingReload = true
      return
    }
    this.loadingChats = true
    const session = this.session
    const folder = this.showArchived
    try {
      const fetchLimit = Math.min(200, Math.max(CHAT_PAGE_SIZE, this.chats.length))
      const [page, count] = await Promise.all([getChats(0, '', fetchLimit, folder), archivedCount()])
      if (session !== this.session || folder !== this.showArchived) return
      this.archiveCount = count
      const list = page ?? []
      if (list.length > 0) {
        const last = list[list.length - 1]
        this.cursorTs = last.lastMessageTs
        this.cursorId = last.id
      } else {
        this.cursorTs = 0
        this.cursorId = ''
      }
      let nextChats = list
      if (
        this.activeChatId &&
        !nextChats.some((c) => c.id === this.activeChatId)
      ) {
        const existingActive = this.chats.find((c) => c.id === this.activeChatId)
        if (existingActive) {
          nextChats = [...nextChats, existingActive]
        }
      }
      this.chats = nextChats
      this.hasMoreChats = list.length === fetchLimit
    } catch {
      // Cache may still be initializing before wa:ready fires
    } finally {
      if (session !== this.session) return
      this.loadingChats = false
      if (this.pendingReload) {
        this.pendingReload = false
        void this.reloadChats()
      }
    }
  }

  async loadMoreChats(): Promise<void> {
    if (this.loadingChats || !this.hasMoreChats || !this.cursorId) return
    this.loadingChats = true
    const session = this.session
    const folder = this.showArchived
    try {
      const next = await getChats(this.cursorTs, this.cursorId, CHAT_PAGE_SIZE, folder)
      if (session !== this.session || folder !== this.showArchived) return
      if (!next || next.length === 0) {
        this.hasMoreChats = false
        return
      }
      const last = next[next.length - 1]
      this.cursorTs = last.lastMessageTs
      this.cursorId = last.id
      const seen = new Set(this.chats.map((c) => c.id))
      const appended = next.filter((c) => !seen.has(c.id))
      this.chats = [...this.chats, ...appended]
      this.hasMoreChats = next.length === CHAT_PAGE_SIZE
    } catch {
      // Ignore transient load-more errors
    } finally {
      if (session !== this.session) return
      this.loadingChats = false
      if (this.pendingReload) {
        this.pendingReload = false
        void this.reloadChats()
      }
    }
  }

  switchFolder(): void {
    this.showArchived = !this.showArchived
    this.hasMoreChats = false
    void this.reloadChats()
  }

  async selectChat(chatId: string): Promise<void> {
    this.pendingIds.clear()
    this.changes.clear()
    const token = ++this.selectToken
    const switched = this.activeChatId !== chatId
    this.activeChatId = chatId
    if (switched) {
      this.messages = []
      this.hasMoreMessages = false
    }
    void setActiveChat(chatId).catch(() => {})
    this.replyTo = null
    if (switched) this.clearPendingAttachment()
    this.sendError = null
    this.loadingChat = true
    this.loadingOlder = false

    let selectedChat = this.chats.find((c) => c.id === chatId) ?? null
    if (!selectedChat) {
      try {
        const fetched = await getChat(chatId)
        if (fetched && token === this.selectToken) {
          selectedChat = fetched
          if (fetched.hidden) {
            await setChatHidden(chatId, false)
            if (token !== this.selectToken) return
            selectedChat = store.Chat.createFrom({ ...fetched, hidden: false })
          }
          this.chats = [selectedChat, ...this.chats.filter((c) => c.id !== chatId)].sort(compareChats)
        }
      } catch {
        // Ignore
      }
    } else if (selectedChat.hidden) {
      try {
        await setChatHidden(chatId, false)
        if (token !== this.selectToken) return
        this.chats = this.chats.map((c) =>
          c.id === chatId ? store.Chat.createFrom({ ...c, hidden: false }) : c,
        )
      } catch {
        // Ignore
      }
    }

    if (token !== this.selectToken) return
    try {
      const msgs = await getMessages(chatId, 0, '', MSG_PAGE_SIZE)
      if (token !== this.selectToken) return
      this.messages = msgs ?? []
      this.hasMoreMessages = this.messages.length === MSG_PAGE_SIZE
      this.chatSwitchSeq++
      void this.markActiveChatRead()
    } catch {
      if (token === this.selectToken) {
        this.messages = []
        this.hasMoreMessages = false
        this.showToast('Failed to load messages', true)
      }
    } finally {
      if (token === this.selectToken) {
        this.loadingChat = false
        if (this.pendingLiveChatId === chatId) {
          this.pendingLiveChatId = null
          for (const id of this.pendingIds) void this.handleIncomingMessage(chatId, id)
          this.pendingIds.clear()
        }
      }
    }
  }

  /** Opens a chat and scrolls to one message, loading history back to it. */
  async jumpToMessage(chatId: string, messageId: string): Promise<void> {
    if (this.activeChatId !== chatId || this.loadingChat) await this.selectChat(chatId)
    if (this.activeChatId !== chatId) return
    const token = this.selectToken
    let found = this.messages.some((m) => m.id === messageId)
    if (!found && this.messages.length > 0) {
      this.loadingOlder = true
      try {
        const loaded: store.Message[] = []
        let oldest = this.messages[0]
        let more = this.hasMoreMessages
        for (let i = 0; i < MAX_JUMP_PAGES && more && !found; i++) {
          const page = await getMessages(chatId, oldest.timestamp, oldest.id, MAX_PAGE_SIZE)
          if (token !== this.selectToken) return
          if (!page?.length) {
            more = false
            break
          }
          loaded.push(...page)
          oldest = page[0]
          more = page.length === MAX_PAGE_SIZE
          found = page.some((m) => m.id === messageId)
        }
        if (found) {
          this.mergeMessages(loaded)
          this.hasMoreMessages = more
        }
      } catch {
        // Reported below
      } finally {
        if (token === this.selectToken) this.loadingOlder = false
      }
    }
    if (found) this.jumpTarget = { messageId }
    else this.showToast('Could not find that message in the chat history', true)
  }

  async loadOlderMessages(): Promise<number> {
    if (
      !this.activeChatId ||
      this.loadingOlder ||
      this.loadingChat ||
      !this.hasMoreMessages ||
      this.messages.length === 0
    ) {
      return 0
    }

    const token = this.selectToken
    const chatId = this.activeChatId
    const oldest = this.messages[0]
    this.loadingOlder = true
    try {
      const older = await getMessages(chatId, oldest.timestamp, oldest.id, MSG_PAGE_SIZE)
      if (token !== this.selectToken || this.activeChatId !== chatId) return 0
      if (!older || older.length === 0) {
        this.hasMoreMessages = false
        return 0
      }
      const existingIds = new Set(this.messages.map((m) => m.id))
      const uniqueOlder = older.filter((m) => !existingIds.has(m.id))
      if (uniqueOlder.length === 0) {
        this.hasMoreMessages = false
        return 0
      }
      this.messages = [...uniqueOlder, ...this.messages]
      this.hasMoreMessages = older.length === MSG_PAGE_SIZE
      return uniqueOlder.length
    } catch {
      return 0
    } finally {
      if (token === this.selectToken) {
        this.loadingOlder = false
      }
    }
  }

  sendText(text: string, explicitReplyId?: string, preview = true): Promise<boolean> {
    const chatId = this.activeChatId
    const trimmed = text.trim()
    if (!chatId || !trimmed) return Promise.resolve(false)

    const reply = explicitReplyId !== undefined ? null : this.replyTo
    const replyId = explicitReplyId ?? (reply?.id ?? '')
    this.sendError = null

    const session = this.session
    const prev = this.sendQueues.get(chatId) ?? Promise.resolve()
    const task = prev.then(async (): Promise<boolean> => {
      try {
        if (session !== this.session) return false
        const owner = this.selfJID || await getSelfJID()
        if (!owner || session !== this.session) return false
        await sendMessage(chatId, trimmed, replyId, owner, preview)
        if (session !== this.session) return false
        if (this.activeChatId === chatId && reply && this.replyTo === reply) {
          this.replyTo = null
        }
        return true
      } catch (err) {
        if (session === this.session && this.activeChatId === chatId) {
          this.sendError = err instanceof Error ? err.message : String(err)
        }
        return false
      }
    })
    const queued = task.then(
      () => undefined,
      () => undefined,
    )
    this.sendQueues.set(chatId, queued)
    void queued.then(() => {
      if (this.sendQueues.get(chatId) === queued) {
        this.sendQueues.delete(chatId)
      }
    })
    return task
  }

  sendPendingAttachment(caption: string, videoMeta?: OutgoingVideoMeta): boolean {
    const t = this.preview
    if (!t || t.chat !== this.activeChatId || t.phase === 'failed') return false
    t.caption = caption.trim()
    t.reply = this.replyTo?.id ?? ''
    t.videoMeta = videoMeta
    t.confirmed = true
    this.replyTo = null
    this.previewId = null
    if (t.phase === 'ready') void this.finishTransfer(t)
    return true
  }

  async sendSticker(id: string, source: 'favorite' | 'own' | 'recent'): Promise<void> {
    const session = this.session
    const chatId = this.activeChatId
    if (!chatId || this.uploadingMedia) return
    const reply = this.replyTo
    this.uploadingMedia = true
    this.sendError = null
    try {
      const send = source === 'own' ? sendOwnSticker : source === 'recent' ? sendRecentSticker : sendFavoriteSticker
      await send(chatId, id, reply?.id ?? '')
      if (session !== this.session) return
      if (this.activeChatId === chatId && this.replyTo === reply) this.replyTo = null
    } catch (err) {
      if (session !== this.session) return
      if (this.activeChatId === chatId) this.sendError = String(err)
    } finally {
      if (session === this.session) this.uploadingMedia = false
    }
  }

  async downloadMedia(chatId: string, messageId: string): Promise<void> {
    const session = this.session
    const key = `${chatId}:${messageId}`
    if (key in this.mediaErrors) {
      const next = { ...this.mediaErrors }
      delete next[key]
      this.mediaErrors = next
    }
    try {
      await downloadMedia(chatId, messageId)
    } catch (err) {
      if (session !== this.session) return
      this.mediaErrors = {
        ...this.mediaErrors,
        [key]: err instanceof Error ? err.message : String(err),
      }
    }
  }

  async openMedia(chatId: string, messageId: string): Promise<void> {
    const session = this.session
    const key = `${chatId}:${messageId}`
    try {
      await openMediaFile(chatId, messageId)
    } catch (err) {
      if (session !== this.session) return
      this.mediaErrors = {
        ...this.mediaErrors,
        [key]: err instanceof Error ? err.message : String(err),
      }
    }
  }

  async markActiveChatRead(): Promise<void> {
    if (!document.hasFocus()) return
    const chat = this.activeChat
    if (!chat || chat.unreadCount <= 0) return

    const session = this.session
    const chatId = chat.id
    const unread = chat.unreadCount
    this.chats = this.chats.map((c) => (c.id === chatId ? { ...c, unreadCount: 0 } : c))
    try {
      await markChatRead(chatId)
    } catch {
      if (session !== this.session) return
      // Restore the count so the next focus or open retries
      this.chats = this.chats.map((c) =>
        c.id === chatId && c.unreadCount === 0 ? { ...c, unreadCount: unread } : c,
      )
    }
  }

  selectAdjacentChat(delta: -1 | 1): void {
    const visible = this.chats.filter((c) => (this.showArchived ? c.archived : !c.archived))
    if (visible.length === 0) return
    const idx = this.activeChatId
      ? visible.findIndex((c) => c.id === this.activeChatId)
      : -1
    const nextIdx =
      idx === -1
        ? 0
        : Math.max(0, Math.min(visible.length - 1, idx + delta))
    const nextChat = visible[nextIdx]
    if (nextChat && nextChat.id !== this.activeChatId) {
      void this.selectChat(nextChat.id)
    }
  }

  private async handleIncomingMessage(chatId: string, id: string): Promise<void> {
    const refresh = this.refreshChat(chatId)
    if (this.activeChatId !== chatId) return
    if (this.loadingChat) {
      this.pendingLiveChatId = chatId
      this.pendingIds.add(id)
      return
    }
    const token = this.selectToken
    const change = Symbol()
    this.changes.set(id, change)
    try {
      const affected = [id, ...this.messages.filter(m => m.replyToId === id).map(m => m.id)]
      const rows = await Promise.all(affected.map(key => getMessage(chatId, key)))
      if (token !== this.selectToken || this.changes.get(id) !== change) return
      const incoming = rows.filter((row): row is store.Message => row !== null)
      const removed = new Set(affected.filter((_, i) => !rows[i]))
      if (removed.size) this.messages = this.messages.filter(m => !removed.has(m.id))
      if ((!rows[0] || rows[0].deleted) && this.replyTo?.id === id) this.replyTo = null
      this.mergeMessages(incoming)
      this.liveMessageSeq++
      await refresh
      if (rows[0] && !rows[0].deleted && token === this.selectToken) void this.markActiveChatRead()
    } catch {
      if (token === this.selectToken) void this.refreshActiveMessages()
    } finally {
      if (this.changes.get(id) === change) this.changes.delete(id)
    }
  }

  private handleReceipt(chatId: string, messageIds: string[], status: string): void {
    if (this.activeChatId !== chatId || !messageIds?.length) return
    const idSet = new Set(messageIds)
    const isFailed = status === 'failed'
    const rank = STATUS_RANK[status] ?? 0
    let changed = false
    const next = this.messages.map((m) => {
      if (!idSet.has(m.id)) return m
      if (!isFailed && (STATUS_RANK[m.status ?? ''] ?? 0) >= rank) return m
      changed = true
      return store.Message.createFrom({ ...m, status })
    })
    if (changed) {
      this.messages = next
    }
  }

  private handleTyping(evt: TypingEventPayload): void {
    const prevTimer = this.typingTimers.get(evt.chatId)
    if (prevTimer) {
      clearTimeout(prevTimer)
      this.typingTimers.delete(evt.chatId)
    }

    if (!evt.typing) {
      if (evt.chatId in this.typingByChat) {
        const copy = { ...this.typingByChat }
        delete copy[evt.chatId]
        this.typingByChat = copy
      }
      return
    }

    const action = evt.media === 'audio' ? 'recording audio…' : 'typing…'
    const chat = this.chats.find((c) => c.id === evt.chatId)
    const label = chat?.isGroup
      ? `${evt.senderName || formatJidLabel(evt.senderJid)} is ${action}`
      : action

    this.typingByChat = { ...this.typingByChat, [evt.chatId]: label }
    const timer = setTimeout(() => {
      this.typingTimers.delete(evt.chatId)
      const copy = { ...this.typingByChat }
      delete copy[evt.chatId]
      this.typingByChat = copy
    }, 10_000)
    this.typingTimers.set(evt.chatId, timer)
  }

  private handleMediaEvent(evt: MediaEventPayload): void {
    const key = `${evt.chatId}:${evt.messageId}`
    if (evt.error) {
      this.mediaErrors = { ...this.mediaErrors, [key]: evt.error }
    } else if (key in this.mediaErrors) {
      const nextErr = { ...this.mediaErrors }
      delete nextErr[key]
      this.mediaErrors = nextErr
    }

    if (this.activeChatId !== evt.chatId) return
    let changed = false
    const next = this.messages.map((m) => {
      if (m.id !== evt.messageId) return m
      changed = true
      const prevMedia = m.media ?? { mime: '', size: 0, status: evt.status }
      return store.Message.createFrom({ ...m, media: { ...prevMedia, status: evt.status } })
    })
    if (changed) {
      this.messages = next
    }
  }

  private async refreshSelfJID(): Promise<void> {
    const session = this.session
    try {
      const [jid, ids] = await Promise.all([getSelfJID(), getSelfIDs()])
      if (session !== this.session) return
      if (jid) this.selfJID = jid
      if (ids && ids.length > 0) this.selfIDs = ids
    } catch {
      // Ignore while initializing
    }
  }

  private mergeMessages(incoming: store.Message[]): void {
    const byId = new Map(this.messages.map((m) => [m.id, m]))
    for (const m of incoming) byId.set(m.id, m)
    this.messages = Array.from(byId.values()).sort(compareMessages)
  }

  private async refreshActiveMessages(): Promise<void> {
    const chatId = this.activeChatId
    if (!chatId || this.loadingChat || this.loadingOlder) return
    const token = this.selectToken
    try {
      // Refresh everything on screen, page by page, without dropping history loaded by scrolling.
      const wanted = Math.max(MSG_PAGE_SIZE, this.messages.length)
      let seen = 0
      let beforeTs = 0
      let beforeId = ''
      while (seen < wanted) {
        const limit = Math.min(MAX_PAGE_SIZE, wanted - seen)
        const page = await getMessages(chatId, beforeTs, beforeId, limit)
        if (token !== this.selectToken || this.activeChatId !== chatId || !page?.length) return
        this.mergeMessages(page)
        if (page.length < limit) return
        seen += page.length
        beforeTs = page[0].timestamp
        beforeId = page[0].id
      }
    } catch {
      // Ignore
    }
  }

  bumpAvatarVersion(jid: string): void {
    if (!jid) return
    const next = (this.avatarVersions[jid] ?? 0) + 1
    this.avatarVersions = { ...this.avatarVersions, [jid]: next }
  }

  private async refreshChat(chatId: string): Promise<void> {
    const session = this.session
    const revision = Symbol()
    this.refreshes.set(chatId, revision)
    try {
      const updated = await getChat(chatId)
      if (session !== this.session || !updated || this.refreshes.get(chatId) !== revision) return
      if (this.chats.find(c => c.id === chatId)?.archived !== updated.archived) this.scheduleReload()
      if (updated.hidden) {
        this.chats = this.chats.filter((c) => c.id !== chatId)
        return
      }
      const idx = this.chats.findIndex((c) => c.id === chatId)
      if (idx === -1) {
        this.chats = [updated, ...this.chats].sort(compareChats)
      } else {
        const copy = this.chats.slice()
        copy[idx] = updated
        this.chats = copy.sort(compareChats)
      }
    } catch {
      // Ignore
    } finally {
      if (this.refreshes.get(chatId) === revision) this.refreshes.delete(chatId)
    }
  }

  private handleReactionEvent(evt: ReactionEventPayload): void {
    if (this.activeChatId !== evt.chatId) return
    let changed = false
    const next = this.messages.map((m) => {
      if (m.id !== evt.messageId) return m
      changed = true
      const existing = (m.reactions ?? []).filter((r) => r.senderJid !== evt.senderJid)
      if (evt.emoji) {
        existing.push({ senderJid: evt.senderJid, emoji: evt.emoji, timestamp: Math.floor(Date.now() / 1000) })
      }
      return store.Message.createFrom({ ...m, reactions: existing })
    })
    if (changed) {
      this.messages = next
      this.lastReactedMsgId = evt.messageId
      this.reactionSeq += 1
    }
  }

  showToast(text: string, isError = false): void {
    if (isError) {
      console.error('[wa-desktop]', text)
    }
    if (this.toastTimer) clearTimeout(this.toastTimer)
    this.toast = { text, isError }
    this.toastTimer = setTimeout(() => {
      this.toastTimer = null
      this.toast = null
    }, isError ? 5000 : 2600)
  }

  private isOwnSender(senderJid: string): boolean {
    if (!senderJid) return false
    if (this.selfJID && senderJid === this.selfJID) return true
    const user = senderJid.split('@')[0]
    return Boolean(user && this.selfIDs.includes(user))
  }

  async reactToMessage(msg: store.Message, emoji: string): Promise<void> {
    const session = this.session
    const mine = (msg.reactions ?? []).find((r) => this.isOwnSender(r.senderJid))
    const nextEmoji = mine?.emoji === emoji ? '' : emoji
    const senderForTarget = msg.fromMe ? '' : msg.senderJid
    try {
      await apiSendReaction(msg.chatId, msg.id, senderForTarget, nextEmoji)
    } catch (err) {
      if (session !== this.session) return
      const text = err instanceof Error ? err.message : String(err)
      this.sendError = text
      this.showToast(text, true)
    }
  }

  async deleteMessage(msg: store.Message, forEveryone: boolean): Promise<void> {
    const session = this.session
    try {
      await apiDeleteMessage(msg.chatId, msg.id, forEveryone)
      if (session !== this.session) return
      if (this.activeChatId === msg.chatId) {
        if (!forEveryone) {
          this.messages = this.messages.filter((m) => m.id !== msg.id)
        } else {
          this.messages = this.messages.map((m) =>
            m.id === msg.id
              ? store.Message.createFrom({ ...m, deleted: true, body: '', reactions: [] })
              : m,
          )
        }
      }
      await this.handleIncomingMessage(msg.chatId, msg.id)
      if (session !== this.session) return
      this.showToast(forEveryone ? 'Message deleted for everyone' : 'Message deleted for you')
    } catch (err) {
      if (session !== this.session) return
      const text = err instanceof Error ? err.message : String(err)
      this.sendError = text
      this.showToast(text, true)
    }
  }

  /** Returns the chats the message could not be sent to. */
  async forwardMessage(fromChatId: string, messageId: string, toChatIds: string[]): Promise<string[]> {
    const session = this.session
    if (!fromChatId || !messageId || toChatIds.length === 0) return toChatIds
    try {
      const failed = await apiForwardMessage(fromChatId, messageId, toChatIds)
      if (session !== this.session) return toChatIds
      if (failed.length > 0) {
        this.showToast(
          `Forwarded to ${toChatIds.length - failed.length} of ${toChatIds.length} chats. The failed ones are still selected.`,
          true,
        )
      } else {
        this.showToast(
          toChatIds.length === 1 ? 'Message forwarded' : `Message forwarded to ${toChatIds.length} chats`,
        )
      }
      return failed
    } catch (err) {
      if (session !== this.session) return toChatIds
      const text = err instanceof Error ? err.message : String(err)
      this.showToast(text, true)
      return toChatIds
    }
  }

  async togglePin(chat: store.Chat): Promise<void> {
    const session = this.session
    const nextPinned = chat.pinned === 0
    try {
      await setChatPin(chat.id, nextPinned)
      if (session !== this.session) return
      await this.refreshChat(chat.id)
      if (session !== this.session) return
      this.showToast(nextPinned ? 'Chat pinned' : 'Chat unpinned')
    } catch (err) {
      if (session !== this.session) return
      const text = err instanceof Error ? err.message : String(err)
      this.showToast(text, true)
    }
  }

  async toggleArchive(chat: store.Chat): Promise<void> {
    const session = this.session
    const nextArchived = !chat.archived
    try {
      await setChatArchive(chat.id, nextArchived)
      if (session !== this.session) return
      await this.refreshChat(chat.id)
      if (session !== this.session) return
      await this.reloadChats()
      if (session !== this.session) return
      this.showToast(nextArchived ? 'Chat archived' : 'Chat unarchived')
    } catch (err) {
      if (session !== this.session) return
      const text = err instanceof Error ? err.message : String(err)
      this.showToast(text, true)
    }
  }

  async setMute(chat: store.Chat, mute: boolean, durationSec = 0): Promise<void> {
    const session = this.session
    try {
      await setChatMute(chat.id, mute, durationSec)
      if (session !== this.session) return
      await this.refreshChat(chat.id)
      if (session !== this.session) return
      this.showToast(mute ? 'Chat muted' : 'Chat unmuted')
    } catch (err) {
      if (session !== this.session) return
      const text = err instanceof Error ? err.message : String(err)
      this.showToast(text, true)
    }
  }

  async hideChat(chat: store.Chat): Promise<void> {
    const session = this.session
    try {
      await setChatHidden(chat.id, true)
      if (session !== this.session) return
      this.chats = this.chats.filter((c) => c.id !== chat.id)
      if (this.activeChatId === chat.id) {
        this.activeChatId = null
        this.messages = []
        void setActiveChat('').catch(() => {})
      }
      this.showToast('Chat hidden from sidebar (search or new message will restore it)')
    } catch (err) {
      if (session !== this.session) return
      const text = err instanceof Error ? err.message : String(err)
      this.showToast(text, true)
    }
  }

  async setCustomName(jid: string, name: string): Promise<void> {
    const session = this.session
    try {
      await apiSetCustomName(jid, name)
      if (session !== this.session) return
      await this.refreshChat(jid)
      if (session !== this.session) return
      if (this.activeChatId) {
        void this.refreshActiveMessages()
      }
      this.showToast(name.trim() ? 'Local name updated' : 'Local name reset')
    } catch (err) {
      if (session !== this.session) return
      const text = err instanceof Error ? err.message : String(err)
      this.showToast(text, true)
    }
  }

  async pickCustomAvatar(jid: string): Promise<boolean> {
    const session = this.session
    try {
      const changed = await apiPickCustomAvatar(jid)
      if (session !== this.session) return false
      if (changed) {
        this.bumpAvatarVersion(jid)
        await this.refreshChat(jid)
        if (session !== this.session) return false
        this.showToast('Local avatar updated')
      }
      return changed
    } catch (err) {
      if (session !== this.session) return false
      const text = err instanceof Error ? err.message : String(err)
      this.showToast(text, true)
      return false
    }
  }

  async clearCustomAvatar(jid: string): Promise<void> {
    const session = this.session
    try {
      await apiClearCustomAvatar(jid)
      if (session !== this.session) return
      this.bumpAvatarVersion(jid)
      await this.refreshChat(jid)
      if (session !== this.session) return
      this.showToast('Local avatar reset')
    } catch (err) {
      if (session !== this.session) return
      const text = err instanceof Error ? err.message : String(err)
      this.showToast(text, true)
    }
  }
}

export const chatsStore = new ChatsStore()
