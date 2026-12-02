import { store } from '../../../wailsjs/go/models'
import {
  downloadMedia,
  getChat,
  getChats,
  getMessages,
  markChatRead,
  onBackendReady,
  onContactEvent,
  onFileDropEvent,
  onMediaEvent,
  onMessageEvent,
  onOpenChatEvent,
  onReceiptEvent,
  onSyncEvent,
  onTypingEvent,
  openMediaFile,
  pickAndSendFile,
  sendLocalFile,
  sendMessage,
  setActiveChat,
  uploadMediaFile,
  type MediaEventPayload,
  type TypingEventPayload,
} from '../api/wa'

export type PendingAttachment =
  | { kind: 'file'; file: File; name: string; size: number }
  | { kind: 'path'; path: string; name: string; size: number }
import { formatJidLabel } from '../utils/format'

const CHAT_PAGE_SIZE = 50
const MSG_PAGE_SIZE = 50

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

class ChatsStore {
  chats = $state<store.Chat[]>([])
  hasMoreChats = $state(true)
  loadingChats = $state(false)

  activeChatId = $state<string | null>(null)
  messages = $state<store.Message[]>([])
  hasMoreMessages = $state(false)
  loadingChat = $state(false)
  loadingOlder = $state(false)

  replyTo = $state<store.Message | null>(null)
  pendingAttachment = $state<PendingAttachment | null>(null)
  uploadingMedia = $state(false)
  sendError = $state<string | null>(null)
  mediaErrors = $state<Record<string, string>>({})
  typingByChat = $state<Record<string, string>>({})

  liveMessageSeq = $state(0)
  chatSwitchSeq = $state(0)

  private syncDebounce: ReturnType<typeof setTimeout> | null = null
  private typingTimers = new Map<string, ReturnType<typeof setTimeout>>()
  private selectToken = 0

  get activeChat(): store.Chat | null {
    if (!this.activeChatId) return null
    return this.chats.find((c) => c.id === this.activeChatId) ?? null
  }

  get activeTypingLabel(): string {
    if (!this.activeChatId) return ''
    return this.typingByChat[this.activeChatId] ?? ''
  }

  init(): () => void {
    const offReady = onBackendReady(() => {
      void this.reloadChats()
    })
    const offSync = onSyncEvent(() => {
      this.scheduleReload()
    })
    const offContact = onContactEvent(() => {
      this.scheduleReload()
    })
    const offMsg = onMessageEvent((evt) => {
      void this.handleIncomingMessage(evt.chatId)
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
    const offDrop = onFileDropEvent((evt) => {
      if (this.activeChatId && evt?.path) {
        this.setPendingPath(evt.path, evt.name, evt.size)
      }
    })
    const offOpenChat = onOpenChatEvent((chatId) => {
      void this.selectChat(chatId)
    })

    void this.reloadChats()

    return () => {
      if (this.syncDebounce) {
        clearTimeout(this.syncDebounce)
        this.syncDebounce = null
      }
      for (const timer of this.typingTimers.values()) {
        clearTimeout(timer)
      }
      this.typingTimers.clear()
      offReady()
      offSync()
      offContact()
      offMsg()
      offReceipt()
      offTyping()
      offMedia()
      offDrop()
      offOpenChat()
    }
  }

  reset(): void {
    this.chats = []
    this.hasMoreChats = false
    this.activeChatId = null
    void setActiveChat('').catch(() => {})
    this.messages = []
    this.hasMoreMessages = false
    this.replyTo = null
    this.pendingAttachment = null
    this.uploadingMedia = false
    this.sendError = null
    this.mediaErrors = {}
    this.typingByChat = {}
  }

  setReplyTo(msg: store.Message | null): void {
    this.replyTo = msg
  }

  setPendingFile(file: File | null): void {
    this.pendingAttachment = file
      ? { kind: 'file', file, name: file.name || 'Pasted image', size: file.size }
      : null
    this.sendError = null
  }

  setPendingPath(path: string, name: string, size: number): void {
    this.pendingAttachment = { kind: 'path', path, name, size }
    this.sendError = null
  }

  clearPendingAttachment(): void {
    this.pendingAttachment = null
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
    if (this.loadingChats) return
    this.loadingChats = true
    try {
      const page = await getChats(0, '', CHAT_PAGE_SIZE)
      this.chats = page ?? []
      this.hasMoreChats = this.chats.length === CHAT_PAGE_SIZE
    } catch {
      // Cache may still be initializing before wa:ready fires
    } finally {
      this.loadingChats = false
    }
  }

  async loadMoreChats(): Promise<void> {
    if (this.loadingChats || !this.hasMoreChats || this.chats.length === 0) return
    const last = this.chats[this.chats.length - 1]
    this.loadingChats = true
    try {
      const next = await getChats(last.lastMessageTs, last.id, CHAT_PAGE_SIZE)
      if (!next || next.length === 0) {
        this.hasMoreChats = false
        return
      }
      const seen = new Set(this.chats.map((c) => c.id))
      const appended = next.filter((c) => !seen.has(c.id))
      this.chats = [...this.chats, ...appended]
      this.hasMoreChats = next.length === CHAT_PAGE_SIZE
    } finally {
      this.loadingChats = false
    }
  }

  async selectChat(chatId: string): Promise<void> {
    const token = ++this.selectToken
    this.activeChatId = chatId
    void setActiveChat(chatId).catch(() => {})
    this.replyTo = null
    this.pendingAttachment = null
    this.sendError = null
    this.loadingChat = true
    this.loadingOlder = false

    if (!this.chats.some((c) => c.id === chatId)) {
      try {
        const fetched = await getChat(chatId)
        if (fetched && token === this.selectToken) {
          this.chats = [fetched, ...this.chats].sort(compareChats)
        }
      } catch {
        // Ignore
      }
    }

    try {
      const msgs = await getMessages(chatId, 0, '', MSG_PAGE_SIZE)
      if (token !== this.selectToken) return
      this.messages = msgs ?? []
      this.hasMoreMessages = this.messages.length === MSG_PAGE_SIZE
      this.chatSwitchSeq++
      void this.markActiveChatRead()
    } finally {
      if (token === this.selectToken) {
        this.loadingChat = false
      }
    }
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

    const chatId = this.activeChatId
    const oldest = this.messages[0]
    this.loadingOlder = true
    try {
      const older = await getMessages(chatId, oldest.timestamp, oldest.id, MSG_PAGE_SIZE)
      if (this.activeChatId !== chatId) return 0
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
    } finally {
      this.loadingOlder = false
    }
  }

  async sendText(text: string): Promise<void> {
    const chatId = this.activeChatId
    const trimmed = text.trim()
    if (!chatId || !trimmed) return

    const replyId = this.replyTo?.id ?? ''
    this.replyTo = null
    this.sendError = null

    try {
      await sendMessage(chatId, trimmed, replyId)
    } catch (err) {
      this.sendError = err instanceof Error ? err.message : String(err)
    }
  }

  async sendPendingAttachment(caption: string): Promise<void> {
    const chatId = this.activeChatId
    const att = this.pendingAttachment
    if (!chatId || !att || this.uploadingMedia) return

    const replyId = this.replyTo?.id ?? ''
    this.pendingAttachment = null
    this.replyTo = null
    this.sendError = null
    this.uploadingMedia = true

    try {
      if (att.kind === 'path') {
        await sendLocalFile(chatId, att.path, caption.trim(), replyId)
      } else {
        await uploadMediaFile(chatId, att.file, caption.trim(), replyId)
      }
    } catch (err) {
      this.sendError = err instanceof Error ? err.message : String(err)
    } finally {
      this.uploadingMedia = false
    }
  }

  async pickAndSendFile(caption = ''): Promise<void> {
    const chatId = this.activeChatId
    if (!chatId || this.uploadingMedia) return

    const replyId = this.replyTo?.id ?? ''
    this.sendError = null
    this.uploadingMedia = true
    try {
      const sent = await pickAndSendFile(chatId, caption.trim(), replyId)
      if (sent) {
        this.replyTo = null
      }
    } catch (err) {
      this.sendError = err instanceof Error ? err.message : String(err)
    } finally {
      this.uploadingMedia = false
    }
  }

  async downloadMedia(chatId: string, messageId: string): Promise<void> {
    const key = `${chatId}:${messageId}`
    if (key in this.mediaErrors) {
      const next = { ...this.mediaErrors }
      delete next[key]
      this.mediaErrors = next
    }
    try {
      await downloadMedia(chatId, messageId)
    } catch (err) {
      this.mediaErrors = {
        ...this.mediaErrors,
        [key]: err instanceof Error ? err.message : String(err),
      }
    }
  }

  async openMedia(chatId: string, messageId: string): Promise<void> {
    const key = `${chatId}:${messageId}`
    try {
      await openMediaFile(chatId, messageId)
    } catch (err) {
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

    const chatId = chat.id
    this.chats = this.chats.map((c) => (c.id === chatId ? { ...c, unreadCount: 0 } : c))
    try {
      await markChatRead(chatId)
    } catch {
      // Ignore transient mark-read errors; next focus or open will retry if needed
    }
  }

  selectAdjacentChat(delta: -1 | 1): void {
    if (this.chats.length === 0) return
    const idx = this.activeChatId
      ? this.chats.findIndex((c) => c.id === this.activeChatId)
      : -1
    const nextIdx =
      idx === -1
        ? 0
        : Math.max(0, Math.min(this.chats.length - 1, idx + delta))
    const nextChat = this.chats[nextIdx]
    if (nextChat && nextChat.id !== this.activeChatId) {
      void this.selectChat(nextChat.id)
    }
  }

  private async handleIncomingMessage(chatId: string): Promise<void> {
    try {
      const updated = await getChat(chatId)
      if (updated) {
        const rest = this.chats.filter((c) => c.id !== chatId)
        this.chats = [updated, ...rest].sort(compareChats)
      }
    } catch {
      // Ignore
    }

    if (this.activeChatId !== chatId) return

    try {
      const latest = await getMessages(chatId, 0, '', MSG_PAGE_SIZE)
      if (this.activeChatId !== chatId || !latest) return
      const byId = new Map(this.messages.map((m) => [m.id, m]))
      for (const m of latest) {
        byId.set(m.id, m)
      }
      this.messages = Array.from(byId.values()).sort((a, b) =>
        a.timestamp !== b.timestamp ? a.timestamp - b.timestamp : a.id.localeCompare(b.id),
      )
      this.liveMessageSeq++
      void this.markActiveChatRead()
    } catch {
      // Ignore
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
}

export const chatsStore = new ChatsStore()
