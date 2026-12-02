const SENDER_COLORS = [
  '#53bdeb',
  '#06cf9c',
  '#f5b841',
  '#ff8a65',
  '#c792ea',
  '#f06292',
  '#4dd0e1',
  '#aed581',
]

export function formatTime(unixSec: number): string {
  if (!unixSec) return ''
  const d = new Date(unixSec * 1000)
  const h = String(d.getHours()).padStart(2, '0')
  const m = String(d.getMinutes()).padStart(2, '0')
  return `${h}:${m}`
}

export function dayKey(unixSec: number): string {
  const d = new Date(unixSec * 1000)
  return `${d.getFullYear()}-${d.getMonth() + 1}-${d.getDate()}`
}

export function formatChatTimestamp(unixSec: number): string {
  if (!unixSec) return ''
  const d = new Date(unixSec * 1000)
  const now = new Date()

  if (dayKey(unixSec) === dayKey(Math.floor(now.getTime() / 1000))) {
    return formatTime(unixSec)
  }

  const yesterday = new Date(now)
  yesterday.setDate(now.getDate() - 1)
  if (
    d.getFullYear() === yesterday.getFullYear() &&
    d.getMonth() === yesterday.getMonth() &&
    d.getDate() === yesterday.getDate()
  ) {
    return 'Yesterday'
  }

  const diffDays = (now.getTime() - d.getTime()) / 86_400_000
  if (diffDays < 7 && diffDays >= 0) {
    return d.toLocaleDateString(undefined, { weekday: 'short' })
  }

  return d.toLocaleDateString(undefined, {
    day: '2-digit',
    month: '2-digit',
    year: '2-digit',
  })
}

export function formatDateSeparator(unixSec: number): string {
  const d = new Date(unixSec * 1000)
  const now = new Date()
  if (dayKey(unixSec) === dayKey(Math.floor(now.getTime() / 1000))) {
    return 'Today'
  }
  const yesterday = new Date(now)
  yesterday.setDate(now.getDate() - 1)
  if (
    d.getFullYear() === yesterday.getFullYear() &&
    d.getMonth() === yesterday.getMonth() &&
    d.getDate() === yesterday.getDate()
  ) {
    return 'Yesterday'
  }
  return d.toLocaleDateString(undefined, {
    month: 'long',
    day: 'numeric',
    year: d.getFullYear() === now.getFullYear() ? undefined : 'numeric',
  })
}

export function formatJidLabel(jid: string): string {
  if (!jid) return ''
  const at = jid.indexOf('@')
  const user = at >= 0 ? jid.slice(0, at) : jid
  const server = at >= 0 ? jid.slice(at + 1) : ''
  if (/^\d+$/.test(user) && (server === '' || server === 's.whatsapp.net')) {
    return `+${user}`
  }
  return user
}

export function replyAuthorFallback(jid?: string): string {
  if (!jid) return 'Quoted message'
  return jid.endsWith('@lid') ? 'Unknown contact' : formatJidLabel(jid)
}

export function formatChatSubtitle(chat: { id: string; isGroup: boolean; phone?: string }): string {
  if (chat.isGroup) return 'Group chat'
  if (chat.phone) return chat.phone
  if (chat.id.endsWith('@s.whatsapp.net')) {
    return formatJidLabel(chat.id)
  }
  return ''
}

export function displayChatName(name: string, id: string): string {
  if (name && name !== id) return name
  return formatJidLabel(id)
}

export function avatarInitials(label: string): string {
  const clean = label.replace(/^\+/, '').trim()
  if (!clean) return '?'
  const parts = clean.split(/\s+/).filter(Boolean)
  if (parts.length >= 2) {
    return (parts[0][0] + parts[1][0]).toUpperCase()
  }
  return clean.slice(0, 2).toUpperCase()
}

export function formatFileSize(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

export function senderColor(seed: string): string {
  let hash = 0
  for (let i = 0; i < seed.length; i++) {
    hash = (hash * 31 + seed.charCodeAt(i)) | 0
  }
  return SENDER_COLORS[Math.abs(hash) % SENDER_COLORS.length]
}
