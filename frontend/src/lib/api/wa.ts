import { ClipboardSetText, EventsOn } from '../../../wailsjs/runtime/runtime'
import {
  ClearCustomAvatar,
  ClearMediaCache,
  DeleteMessage,
  DownloadMedia,
  SaveMediaAs,
  FetchLinkPreview,
  ForwardMessage,
  GetCachedLinkPreview,
  GetCacheStats,
  GetChat,
  GetChats,
  ArchivedCount,
  GetMessage,
  AdjacentMedia,
  EditMessage,
  GetConnectionStatus,
  GetContact,
  GetContactInfo,
  GetCurrentQR,
  GetGroupInfo,
  GetMediaCacheStats,
  GetMessageInfo,
  GetMessages,
  GetSelfIDs,
  GetSelfJID,
  GetSettings,
  ListChatMedia,
  Logout,
  MarkChatRead,
  OpenExternalURL,
  OpenMediaFile,
  PickAndSendFile,
  PickAttachmentPath,
  SaveMessageSticker,
  SaveOwnSticker,
  ListOwnStickers,
  ListRecentStickers,
  DeleteOwnSticker,
  SendOwnSticker,
  SendRecentSticker,
  ListFavoriteStickers,
  SyncFavoriteStickers,
  SendFavoriteSticker,
  PickAndSetGroupPhoto,
  PickCustomAvatar,
  Reconnect,
  RemoveGroupPhoto,
  RequestNewQR,
  SearchChats,
  SearchMessages,
  SendLocalFile,
  SendMessage,
  SendReaction,
  SendTyping,
  SetActiveChat,
  SetChatArchive,
  SetChatHidden,
  SetChatMute,
  SetChatPin,
  SetCustomName,
  UpdateGroupName,
  UpdateGroupTopic,
  UpdateSettings,
} from '../../../wailsjs/go/main/App'
import type { main, media, store, wa } from '../../../wailsjs/go/models'

export type ConnectionState = 'connecting' | 'online' | 'offline' | 'logged_out'

export interface ConnectionStatus {
  state: ConnectionState
  syncing?: boolean
  syncError?: string
  phone?: string
  pushName?: string
  error?: string
}

export interface QRPayload {
  event: 'idle' | 'code' | 'timeout' | 'success' | 'error'
  svg?: string
  timeoutSec?: number
  error?: string
}

export interface CacheStats {
  chats: number
  messages: number
  contacts: number
}

export interface SyncEventPayload {
  syncType: string
  progress: number
  chatsAdded: number
  messagesAdded: number
}

export interface ReceiptEventPayload {
  chatId: string
  messageIds: string[]
  status: string
}

export interface TypingEventPayload {
  chatId: string
  senderJid: string
  senderName?: string
  typing: boolean
  media?: string
}

export interface MediaEventPayload {
  chatId: string
  messageId: string
  status: string
  error?: string
}

export interface DroppedFilePayload {
  path: string
  name: string
  size: number
}

const EVENT_READY = 'wa:ready'
const EVENT_STATUS = 'wa:status'
const EVENT_QR = 'wa:qr'
const EVENT_MESSAGE = 'wa:message'
const EVENT_RECEIPT = 'wa:receipt'
const EVENT_TYPING = 'wa:typing'
const EVENT_SYNC = 'wa:sync'
const EVENT_CONTACT = 'wa:contact'
const EVENT_MEDIA = 'wa:media'
const EVENT_FILEDROP = 'wa:filedrop'
const EVENT_OPEN_CHAT = 'wa:open-chat'
const EVENT_REACTION = 'wa:reaction'
const EVENT_CHAT_UPDATE = 'wa:chat-update'

function normalizeState(state: string): ConnectionState {
  if (
    state === 'connecting' ||
    state === 'online' ||
    state === 'offline' ||
    state === 'logged_out'
  ) {
    return state
  }
  return 'offline'
}

function normalizeQREvent(event: string): QRPayload['event'] {
  if (
    event === 'idle' ||
    event === 'code' ||
    event === 'timeout' ||
    event === 'success' ||
    event === 'error'
  ) {
    return event
  }
  return 'error'
}

export async function getConnectionStatus(): Promise<ConnectionStatus> {
  const raw = await GetConnectionStatus()
  return {
    state: normalizeState(raw.state),
    syncing: raw.syncing,
    syncError: raw.syncError,
    phone: raw.phone,
    pushName: raw.pushName,
    error: raw.error,
  }
}

export async function getCurrentQR(): Promise<QRPayload> {
  const raw = await GetCurrentQR()
  return {
    event: normalizeQREvent(raw.event),
    svg: raw.svg,
    timeoutSec: raw.timeoutSec,
    error: raw.error,
  }
}

export function requestNewQR(): Promise<void> {
  return RequestNewQR()
}

export function reconnect(): Promise<void> {
  return Reconnect()
}

export function logout(): Promise<void> {
  return Logout()
}

export function getCacheStats(): Promise<CacheStats> {
  return GetCacheStats()
}

export const archivedCount = ArchivedCount
export function adjacentMedia(chatId: string, id: string, newer: boolean): Promise<store.Message | null> {
  return AdjacentMedia(chatId, id, newer)
}

export function editMessage(chatId: string, id: string, text: string, owner: string): Promise<void> {
  return EditMessage(chatId, id, text, owner)
}

export function getMessage(chatId: string, id: string): Promise<store.Message | null> {
  return GetMessage(chatId, id)
}

export function getChats(beforeTs = 0, beforeId = '', limit = 50, archived = false): Promise<store.Chat[]> {
  return GetChats(beforeTs, beforeId, limit, archived)
}

export function getChat(chatId: string): Promise<store.Chat | null> {
  return GetChat(chatId)
}

export function searchChats(query: string, limit = 30): Promise<store.Chat[]> {
  return SearchChats(query, limit)
}

export function getMessages(
  chatId: string,
  beforeTs = 0,
  beforeId = '',
  limit = 50,
): Promise<store.Message[]> {
  return GetMessages(chatId, beforeTs, beforeId, limit)
}

export function getContact(jid: string): Promise<store.Contact> {
  return GetContact(jid)
}

export function sendMessage(
  chatId: string,
  text: string,
  replyToId: string,
  owner: string,
  preview: boolean,
): Promise<store.Message> {
  return SendMessage(chatId, text, replyToId, owner, preview)
}

export function sendTyping(chatId: string, typing: boolean): Promise<void> {
  return SendTyping(chatId, typing)
}

export function markChatRead(chatId: string): Promise<void> {
  return MarkChatRead(chatId)
}

export function saveMediaAs(chatId: string, messageId: string): Promise<boolean> {
  return SaveMediaAs(chatId, messageId)
}

export function downloadMedia(chatId: string, messageId: string): Promise<void> {
  return DownloadMedia(chatId, messageId)
}

export function openMediaFile(chatId: string, messageId: string): Promise<void> {
  return OpenMediaFile(chatId, messageId)
}

export const listFavoriteStickers = ListFavoriteStickers
export const syncFavoriteStickers = SyncFavoriteStickers
export const sendFavoriteSticker = SendFavoriteSticker
export const listRecentStickers = ListRecentStickers
export const sendRecentSticker = SendRecentSticker
export const saveMessageSticker = SaveMessageSticker
export const saveOwnSticker = SaveOwnSticker
export const listOwnStickers = ListOwnStickers
export const deleteOwnSticker = DeleteOwnSticker
export const sendOwnSticker = SendOwnSticker
export const pickAttachmentPath = PickAttachmentPath

export function pickAndSendFile(
  chatId: string,
  caption = '',
  replyToId = '',
): Promise<store.Message | null> {
  return PickAndSendFile(chatId, caption, replyToId)
}

export function sendLocalFile(
  chatId: string,
  filePath: string,
  caption = '',
  replyToId = '',
): Promise<store.Message> {
  return SendLocalFile(chatId, filePath, caption, replyToId)
}

export function getMediaCacheStats(): Promise<media.CacheStats> {
  return GetMediaCacheStats()
}

export async function uploadMediaFile(
  chatId: string,
  file: File,
  caption = '',
  replyToId = '',
  kind?: 'voice',
): Promise<store.Message> {
  // Materialize into an in-memory Blob so WebView2's WebResourceRequested handler
  // always receives the full body for disk-backed drag-and-drop File objects.
  const bytes = await file.arrayBuffer()
  if (bytes.byteLength === 0) {
    throw new Error('Cannot send empty file')
  }
  const blob = new Blob([bytes], { type: file.type || 'application/octet-stream' })

  const form = new FormData()
  form.append('chatId', chatId)
  form.append('caption', caption)
  form.append('replyToId', replyToId)
  if (kind) form.append('kind', kind)
  form.append('file', blob, file.name || 'attachment')

  const res = await fetch('/media/upload', {
    method: 'POST',
    body: form,
  })
  if (!res.ok) {
    const msg = (await res.text()).trim()
    throw new Error(msg || `Upload failed (${res.status})`)
  }
  return (await res.json()) as store.Message
}

export function mediaFileUrl(chatId: string, messageId: string, auto = false): string {
  const q = new URLSearchParams({ chat: chatId, id: messageId })
  if (auto) q.set('auto', '1')
  return `/media/file?${q.toString()}`
}

export function mediaThumbUrl(chatId: string, messageId: string): string {
  const q = new URLSearchParams({ chat: chatId, id: messageId })
  return `/media/thumb?${q.toString()}`
}

export function avatarUrl(jid: string, version = 0, full = false): string {
  const q = new URLSearchParams({ jid })
  if (version > 0) q.set('v', String(version))
  if (full) q.set('full', '1')
  return `/media/avatar?${q.toString()}`
}

export function onMediaEvent(handler: (evt: MediaEventPayload) => void): () => void {
  return EventsOn(EVENT_MEDIA, handler)
}

export function onBackendReady(handler: () => void): () => void {
  return EventsOn(EVENT_READY, handler)
}

export function onMessageEvent(handler: (evt: { chatId: string; messageId: string }) => void): () => void {
  return EventsOn(EVENT_MESSAGE, handler)
}

export function onReceiptEvent(handler: (evt: ReceiptEventPayload) => void): () => void {
  return EventsOn(EVENT_RECEIPT, handler)
}

export function onTypingEvent(handler: (evt: TypingEventPayload) => void): () => void {
  return EventsOn(EVENT_TYPING, handler)
}

export function onSyncEvent(handler: (evt: SyncEventPayload) => void): () => void {
  return EventsOn(EVENT_SYNC, handler)
}

export function onContactEvent(handler: (evt: { jid: string }) => void): () => void {
  return EventsOn(EVENT_CONTACT, handler)
}

export function onConnectionStatus(
  handler: (status: ConnectionStatus) => void,
): () => void {
  return EventsOn(
    EVENT_STATUS,
    (raw: { state?: string; syncing?: boolean; syncError?: string; phone?: string; pushName?: string; error?: string }) => {
      handler({
        state: normalizeState(raw?.state ?? 'offline'),
        syncing: raw?.syncing,
        syncError: raw?.syncError,
        phone: raw?.phone,
        pushName: raw?.pushName,
        error: raw?.error,
      })
    },
  )
}

export function onQREvent(handler: (qr: QRPayload) => void): () => void {
  return EventsOn(EVENT_QR, (raw: { event?: string; svg?: string; timeoutSec?: number; error?: string }) => {
    handler({
      event: normalizeQREvent(raw?.event ?? 'idle'),
      svg: raw?.svg,
      timeoutSec: raw?.timeoutSec,
      error: raw?.error,
    })
  })
}

export function setActiveChat(chatId: string): Promise<void> {
  return SetActiveChat(chatId)
}

export function onOpenChatEvent(handler: (chatId: string) => void): () => void {
  return EventsOn(EVENT_OPEN_CHAT, (chatId: string) => {
    if (typeof chatId === 'string' && chatId) {
      handler(chatId)
    }
  })
}

export interface ReactionEventPayload {
  chatId: string
  messageId: string
  senderJid: string
  emoji: string
}

export function onReactionEvent(handler: (evt: ReactionEventPayload) => void): () => void {
  return EventsOn(EVENT_REACTION, handler)
}

export function onChatUpdateEvent(handler: (evt: { chatId: string }) => void): () => void {
  return EventsOn(EVENT_CHAT_UPDATE, handler)
}

export function onSettingsChanged(handler: (settings: main.AppSettings) => void): () => void {
  return EventsOn('wa:settings-changed', (raw: main.AppSettings) => {
    if (raw) handler(raw)
  })
}

export function getSelfJID(): Promise<string> {
  return GetSelfJID()
}

export function searchMessages(query: string, chatId = '', limit = 40): Promise<store.SearchHit[]> {
  return SearchMessages(query, chatId, limit)
}

export function getGroupInfo(chatId: string): Promise<wa.GroupInfo | null> {
  return GetGroupInfo(chatId)
}

export function sendReaction(
  chatId: string,
  messageId: string,
  senderJid: string,
  emoji: string,
): Promise<void> {
  return SendReaction(chatId, messageId, senderJid, emoji)
}

export function deleteMessage(chatId: string, messageId: string, forEveryone: boolean): Promise<void> {
  return DeleteMessage(chatId, messageId, forEveryone)
}

export function setChatPin(chatId: string, pinned: boolean): Promise<void> {
  return SetChatPin(chatId, pinned)
}

export function setChatArchive(chatId: string, archived: boolean): Promise<void> {
  return SetChatArchive(chatId, archived)
}

export function setChatMute(chatId: string, mute: boolean, durationSec: number): Promise<void> {
  return SetChatMute(chatId, mute, durationSec)
}

export function getSettings(): Promise<main.AppSettings> {
  return GetSettings()
}

export function updateSettings(settings: main.AppSettings): Promise<main.AppSettings> {
  return UpdateSettings(settings)
}

export function clearMediaCache(): Promise<media.CacheStats> {
  return ClearMediaCache()
}

export function getSelfIDs(): Promise<string[]> {
  return GetSelfIDs()
}

export function setChatHidden(chatId: string, hidden: boolean): Promise<void> {
  return SetChatHidden(chatId, hidden)
}

export function setCustomName(jid: string, name: string): Promise<void> {
  return SetCustomName(jid, name)
}

export function pickCustomAvatar(jid: string): Promise<boolean> {
  return PickCustomAvatar(jid)
}

export function clearCustomAvatar(jid: string): Promise<void> {
  return ClearCustomAvatar(jid)
}

export function updateGroupName(chatId: string, name: string): Promise<void> {
  return UpdateGroupName(chatId, name)
}

export function updateGroupTopic(chatId: string, topic: string): Promise<void> {
  return UpdateGroupTopic(chatId, topic)
}

export function pickAndSetGroupPhoto(chatId: string): Promise<boolean> {
  return PickAndSetGroupPhoto(chatId)
}

export function removeGroupPhoto(chatId: string): Promise<void> {
  return RemoveGroupPhoto(chatId)
}

export function fetchLinkPreview(rawURL: string): Promise<store.LinkPreview | null> {
  return FetchLinkPreview(rawURL)
}

export function getCachedLinkPreview(rawURL: string): Promise<store.LinkPreview | null> {
  return GetCachedLinkPreview(rawURL)
}

export function openExternalURL(rawURL: string): Promise<void> {
  return OpenExternalURL(rawURL)
}

export async function copyText(text: string): Promise<void> {
  if (!(await ClipboardSetText(text))) throw new Error('Could not copy')
}

/** The version changes with each fetch, so a refreshed picture replaces the one the browser kept. */
export function linkThumbUrl(rawURL: string, version = 0): string {
  const q = new URLSearchParams({ url: rawURL, v: String(version) })
  return `/media/link-thumb?${q.toString()}`
}

export function getMessageInfo(chatId: string, messageId: string): Promise<store.MessageInfo | null> {
  return GetMessageInfo(chatId, messageId)
}

export function forwardMessage(
  fromChatId: string,
  messageId: string,
  toChatIds: string[],
): Promise<string[]> {
  return ForwardMessage(fromChatId, messageId, toChatIds)
}

export function getContactInfo(chatId: string): Promise<wa.ContactInfo | null> {
  return GetContactInfo(chatId)
}

export function listChatMedia(chatId: string, kind: 'media' | 'docs' | 'links', limit = 60): Promise<store.Message[]> {
  return ListChatMedia(chatId, kind, limit)
}

export function onAttachmentProgress(handler: (event: { id: string; percent: number }) => void) {
  return EventsOn('wa:attachment-progress', handler)
}

export async function prepareAttachment(id: string, chat: string, file: File, signal: AbortSignal) {
  if (!file.size) throw new Error('Cannot send an empty file')
  if (file.size > 64 * 1024 * 1024) throw new Error('The maximum file size is 64 MB')
  const query = new URLSearchParams({ chat, name: file.name || 'attachment' })
  // WebView2 requires an in-memory body for disk-backed File objects.
  const body = await file.arrayBuffer()
  const res = await fetch(`/media/attachments/${id}?${query}`, { method: 'POST', body, signal })
  if (!res.ok) throw new Error((await res.text()).trim() || 'Upload failed')
  return await res.json() as string
}

export interface OutgoingVideoMeta {
  width?: number
  height?: number
  duration?: number
  gifPlayback?: boolean
  thumbnail?: string
}

export async function confirmAttachment(
  id: string,
  caption: string,
  reply: string,
  video?: OutgoingVideoMeta,
) {
  const res = await fetch(`/media/attachments/${id}`, {
    method: 'PUT',
    body: JSON.stringify({
      caption,
      reply,
      width: video?.width ?? 0,
      height: video?.height ?? 0,
      duration: video?.duration ?? 0,
      gifPlayback: video?.gifPlayback ?? false,
      thumbnail: video?.thumbnail ?? '',
    }),
  })
  if (!res.ok) throw new Error((await res.text()).trim() || 'Sending failed')
  return await res.json() as store.Message
}

export interface VideoEditOptions {
  start: number
  end: number
  rotate: 0 | 90 | 180 | 270
  crop: 'original' | '9:16' | '4:5' | '1:1' | '16:9'
  mute: boolean
}

/**
 * Calls the backend ffmpeg video editor. Returns null if the backend does not have ffmpeg (501),
 * allowing the caller to use a browser-based fallback.
 */
export async function editVideoOnBackend(
  file: File,
  opts: VideoEditOptions,
  signal?: AbortSignal,
): Promise<File | null> {
  const q = new URLSearchParams({
    start: String(opts.start),
    end: String(opts.end),
    rotate: String(opts.rotate),
    crop: opts.crop,
    mute: opts.mute ? '1' : '0',
  })
  const body = await file.arrayBuffer()
  const res = await fetch(`/media/video-edit?${q.toString()}`, {
    method: 'POST',
    body,
    signal,
  })
  if (res.status === 501) return null
  if (!res.ok) {
    throw new Error((await res.text()).trim() || 'Video editing failed')
  }
  const blob = await res.blob()
  const base = file.name.replace(/\.[^.]+$/, '') || 'video'
  return new File([blob], `${base}-edited.mp4`, { type: 'video/mp4' })
}

export function cancelAttachment(id: string) {
  return fetch(`/media/attachments/${id}`, { method: 'DELETE' })
}
