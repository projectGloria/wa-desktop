export namespace main {
	
	export class AppSettings {
	    theme: string;
	    notificationsEnabled: boolean;
	    startMinimized: boolean;
	    cacheMaxMB: number;
	
	    static createFrom(source: any = {}) {
	        return new AppSettings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.theme = source["theme"];
	        this.notificationsEnabled = source["notificationsEnabled"];
	        this.startMinimized = source["startMinimized"];
	        this.cacheMaxMB = source["cacheMaxMB"];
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

