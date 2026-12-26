export namespace main {
	
	export class AppSettings {
	    theme: string;
	    notificationsEnabled: boolean;
	    startMinimized: boolean;
	    cacheMaxMB: number;
	    linkPreviews: boolean;
	
	    static createFrom(source: any = {}) {
	        return new AppSettings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.theme = source["theme"];
	        this.notificationsEnabled = source["notificationsEnabled"];
	        this.startMinimized = source["startMinimized"];
	        this.cacheMaxMB = source["cacheMaxMB"];
	        this.linkPreviews = source["linkPreviews"];
	    }
	}

}

export namespace media {
	
	export class CacheStats {
	    usedBytes: number;
	    maxBytes: number;
	    fileCount: number;
	
	    static createFrom(source: any = {}) {
	        return new CacheStats(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.usedBytes = source["usedBytes"];
	        this.maxBytes = source["maxBytes"];
	        this.fileCount = source["fileCount"];
	    }
	}

}

export namespace store {
	
	export class Chat {
	    id: string;
	    name: string;
	    isGroup: boolean;
	    unreadCount: number;
	    lastMessageId: string;
	    lastMessagePreview: string;
	    lastMessageTs: number;
	    archived: boolean;
	    pinned: number;
	    muteUntil: number;
	    hidden: boolean;
	    customName?: string;
	    hasCustomAvatar?: boolean;
	    phone?: string;
	
	    static createFrom(source: any = {}) {
	        return new Chat(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.isGroup = source["isGroup"];
	        this.unreadCount = source["unreadCount"];
	        this.lastMessageId = source["lastMessageId"];
	        this.lastMessagePreview = source["lastMessagePreview"];
	        this.lastMessageTs = source["lastMessageTs"];
	        this.archived = source["archived"];
	        this.pinned = source["pinned"];
	        this.muteUntil = source["muteUntil"];
	        this.hidden = source["hidden"];
	        this.customName = source["customName"];
	        this.hasCustomAvatar = source["hasCustomAvatar"];
	        this.phone = source["phone"];
	    }
	}
	export class Contact {
	    jid: string;
	    pushName: string;
	    fullName: string;
	    online: boolean;
	    lastSeen: number;
	    updatedAt: number;
	
	    static createFrom(source: any = {}) {
	        return new Contact(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.jid = source["jid"];
	        this.pushName = source["pushName"];
	        this.fullName = source["fullName"];
	        this.online = source["online"];
	        this.lastSeen = source["lastSeen"];
	        this.updatedAt = source["updatedAt"];
	    }
	}
	export class LinkPreview {
	    url: string;
	    domain: string;
	    title: string;
	    description?: string;
	    siteName?: string;
	    imageUrl?: string;
	    hasImage?: boolean;
	    fetchedAt: number;
	    imageWidth?: number;
	    imageHeight?: number;
	
	    static createFrom(source: any = {}) {
	        return new LinkPreview(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.domain = source["domain"];
	        this.title = source["title"];
	        this.description = source["description"];
	        this.siteName = source["siteName"];
	        this.imageUrl = source["imageUrl"];
	        this.hasImage = source["hasImage"];
	        this.fetchedAt = source["fetchedAt"];
	        this.imageWidth = source["imageWidth"];
	        this.imageHeight = source["imageHeight"];
	    }
	}
	export class Reaction {
	    senderJid: string;
	    emoji: string;
	    timestamp?: number;
	
	    static createFrom(source: any = {}) {
	        return new Reaction(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.senderJid = source["senderJid"];
	        this.emoji = source["emoji"];
	        this.timestamp = source["timestamp"];
	    }
	}
	export class MessageMedia {
	    mime: string;
	    size: number;
	    status: string;
	    fileName?: string;
	    duration?: number;
	    width?: number;
	    height?: number;
	    isPtt?: boolean;
	    isAnimated?: boolean;
	    hasThumb?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new MessageMedia(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mime = source["mime"];
	        this.size = source["size"];
	        this.status = source["status"];
	        this.fileName = source["fileName"];
	        this.duration = source["duration"];
	        this.width = source["width"];
	        this.height = source["height"];
	        this.isPtt = source["isPtt"];
	        this.isAnimated = source["isAnimated"];
	        this.hasThumb = source["hasThumb"];
	    }
	}
	export class Message {
	    id: string;
	    seq?: number;
	    chatId: string;
	    senderJid: string;
	    senderName?: string;
	    fromMe: boolean;
	    timestamp: number;
	    type: string;
	    body: string;
	    replyToId?: string;
	    replyToSender?: string;
	    replyToSenderName?: string;
	    replyToPreview?: string;
	    replyToType?: string;
	    replyToHasThumb?: boolean;
	    replyToMediaStatus?: string;
	    status?: string;
	    edited?: boolean;
	    deleted?: boolean;
	    media?: MessageMedia;
	    reactions?: Reaction[];
	    mentions?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new Message(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.seq = source["seq"];
	        this.chatId = source["chatId"];
	        this.senderJid = source["senderJid"];
	        this.senderName = source["senderName"];
	        this.fromMe = source["fromMe"];
	        this.timestamp = source["timestamp"];
	        this.type = source["type"];
	        this.body = source["body"];
	        this.replyToId = source["replyToId"];
	        this.replyToSender = source["replyToSender"];
	        this.replyToSenderName = source["replyToSenderName"];
	        this.replyToPreview = source["replyToPreview"];
	        this.replyToType = source["replyToType"];
	        this.replyToHasThumb = source["replyToHasThumb"];
	        this.replyToMediaStatus = source["replyToMediaStatus"];
	        this.status = source["status"];
	        this.edited = source["edited"];
	        this.deleted = source["deleted"];
	        this.media = this.convertValues(source["media"], MessageMedia);
	        this.reactions = this.convertValues(source["reactions"], Reaction);
	        this.mentions = source["mentions"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ReactionDetail {
	    senderJid: string;
	    displayName?: string;
	    emoji: string;
	    timestamp?: number;
	
	    static createFrom(source: any = {}) {
	        return new ReactionDetail(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.senderJid = source["senderJid"];
	        this.displayName = source["displayName"];
	        this.emoji = source["emoji"];
	        this.timestamp = source["timestamp"];
	    }
	}
	export class ReceiptDetail {
	    userJid: string;
	    displayName?: string;
	    deliveredAt?: number;
	    readAt?: number;
	    playedAt?: number;
	
	    static createFrom(source: any = {}) {
	        return new ReceiptDetail(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.userJid = source["userJid"];
	        this.displayName = source["displayName"];
	        this.deliveredAt = source["deliveredAt"];
	        this.readAt = source["readAt"];
	        this.playedAt = source["playedAt"];
	    }
	}
	export class MessageInfo {
	    chatId: string;
	    messageId: string;
	    fromMe: boolean;
	    timestamp: number;
	    status?: string;
	    edited?: boolean;
	    receipts: ReceiptDetail[];
	    reactions: ReactionDetail[];
	
	    static createFrom(source: any = {}) {
	        return new MessageInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.chatId = source["chatId"];
	        this.messageId = source["messageId"];
	        this.fromMe = source["fromMe"];
	        this.timestamp = source["timestamp"];
	        this.status = source["status"];
	        this.edited = source["edited"];
	        this.receipts = this.convertValues(source["receipts"], ReceiptDetail);
	        this.reactions = this.convertValues(source["reactions"], ReactionDetail);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	
	
	
	export class SearchHit {
	    chatId: string;
	    chatName: string;
	    messageId: string;
	    senderName?: string;
	    body: string;
	    timestamp: number;
	    fromMe: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SearchHit(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.chatId = source["chatId"];
	        this.chatName = source["chatName"];
	        this.messageId = source["messageId"];
	        this.senderName = source["senderName"];
	        this.body = source["body"];
	        this.timestamp = source["timestamp"];
	        this.fromMe = source["fromMe"];
	    }
	}
	export class Stats {
	    chats: number;
	    messages: number;
	    contacts: number;
	
	    static createFrom(source: any = {}) {
	        return new Stats(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.chats = source["chats"];
	        this.messages = source["messages"];
	        this.contacts = source["contacts"];
	    }
	}

}

export namespace wa {
	
	export class ContactInfo {
	    jid: string;
	    displayName: string;
	    customName?: string;
	    pushName?: string;
	    phone?: string;
	    about?: string;
	    verifiedName?: string;
	    hasCustomAvatar?: boolean;
	    isMuted?: boolean;
	    muteUntil?: number;
	    pinned?: number;
	    archived?: boolean;
	    commonGroups: store.Chat[];
	
	    static createFrom(source: any = {}) {
	        return new ContactInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.jid = source["jid"];
	        this.displayName = source["displayName"];
	        this.customName = source["customName"];
	        this.pushName = source["pushName"];
	        this.phone = source["phone"];
	        this.about = source["about"];
	        this.verifiedName = source["verifiedName"];
	        this.hasCustomAvatar = source["hasCustomAvatar"];
	        this.isMuted = source["isMuted"];
	        this.muteUntil = source["muteUntil"];
	        this.pinned = source["pinned"];
	        this.archived = source["archived"];
	        this.commonGroups = this.convertValues(source["commonGroups"], store.Chat);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class GroupParticipantInfo {
	    jid: string;
	    name: string;
	    phone?: string;
	    isAdmin: boolean;
	    isSuperAdmin: boolean;
	
	    static createFrom(source: any = {}) {
	        return new GroupParticipantInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.jid = source["jid"];
	        this.name = source["name"];
	        this.phone = source["phone"];
	        this.isAdmin = source["isAdmin"];
	        this.isSuperAdmin = source["isSuperAdmin"];
	    }
	}
	export class GroupInfo {
	    jid: string;
	    name: string;
	    topic: string;
	    createdAt: number;
	    participantCount: number;
	    participants: GroupParticipantInfo[];
	    isLocked: boolean;
	    selfIsAdmin: boolean;
	    canEditInfo: boolean;
	
	    static createFrom(source: any = {}) {
	        return new GroupInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.jid = source["jid"];
	        this.name = source["name"];
	        this.topic = source["topic"];
	        this.createdAt = source["createdAt"];
	        this.participantCount = source["participantCount"];
	        this.participants = this.convertValues(source["participants"], GroupParticipantInfo);
	        this.isLocked = source["isLocked"];
	        this.selfIsAdmin = source["selfIsAdmin"];
	        this.canEditInfo = source["canEditInfo"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class QREvent {
	    event: string;
	    svg?: string;
	    timeoutSec?: number;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new QREvent(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.event = source["event"];
	        this.svg = source["svg"];
	        this.timeoutSec = source["timeoutSec"];
	        this.error = source["error"];
	    }
	}
	export class Status {
	    state: string;
	    syncing?: boolean;
	    syncError?: string;
	    phone?: string;
	    pushName?: string;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new Status(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.state = source["state"];
	        this.syncing = source["syncing"];
	        this.syncError = source["syncError"];
	        this.phone = source["phone"];
	        this.pushName = source["pushName"];
	        this.error = source["error"];
	    }
	}

}

