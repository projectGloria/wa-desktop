package store

// Chat represents a WhatsApp conversation row in the local cache.
type Chat struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	IsGroup            bool   `json:"isGroup"`
	UnreadCount        int    `json:"unreadCount"`
	LastMessageID      string `json:"lastMessageId"`
	LastMessagePreview string `json:"lastMessagePreview"`
	LastMessageTS      int64  `json:"lastMessageTs"`
	Archived           bool   `json:"archived"`
	Pinned             int64  `json:"pinned"`
	MuteUntil          int64  `json:"muteUntil"`
	Hidden             bool   `json:"hidden"`
	CustomName         string `json:"customName,omitempty"`
	HasCustomAvatar    bool   `json:"hasCustomAvatar,omitempty"`
	Phone              string `json:"phone,omitempty"`
}

// MessageMedia is the lightweight media summary attached to a Message for UI rendering.
// Encryption keys and local filesystem paths are intentionally excluded.
type MessageMedia struct {
	Mime       string `json:"mime"`
	Size       int64  `json:"size"`
	Status     string `json:"status"` // pending, downloading, ready, error
	FileName   string `json:"fileName,omitempty"`
	Duration   int    `json:"duration,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	IsPTT      bool   `json:"isPtt,omitempty"`
	IsAnimated bool   `json:"isAnimated,omitempty"`
	HasThumb   bool   `json:"hasThumb,omitempty"`
}

// Message represents a single WhatsApp message row in the local cache.
type Message struct {
	ExpiresAt          int64             `json:"-"`
	ID                 string            `json:"id"`
	Seq                int64             `json:"seq,omitempty"`
	ChatID             string            `json:"chatId"`
	SenderJID          string            `json:"senderJid"`
	SenderName         string            `json:"senderName,omitempty"`
	FromMe             bool              `json:"fromMe"`
	Timestamp          int64             `json:"timestamp"`
	Type               string            `json:"type"`
	Body               string            `json:"body"`
	ReplyToID          string            `json:"replyToId,omitempty"`
	ReplyToSender      string            `json:"replyToSender,omitempty"`
	ReplyToSenderName  string            `json:"replyToSenderName,omitempty"`
	ReplyToPreview     string            `json:"replyToPreview,omitempty"`
	ReplyToType        string            `json:"replyToType,omitempty"`
	ReplyToHasThumb    bool              `json:"replyToHasThumb,omitempty"`
	ReplyToMediaStatus string            `json:"replyToMediaStatus,omitempty"`
	Status             string            `json:"status,omitempty"`
	Edited             bool              `json:"edited,omitempty"`
	Deleted            bool              `json:"deleted,omitempty"`
	Media              *MessageMedia     `json:"media,omitempty"`
	Reactions          []Reaction        `json:"reactions,omitempty"`
	Mentions           map[string]string `json:"mentions,omitempty"`
}

// LocalOverride stores UI-only local display name and avatar overrides for a JID.
type LocalOverride struct {
	JID        string `json:"jid"`
	CustomName string `json:"customName"`
	AvatarPath string `json:"-"`
	HasAvatar  bool   `json:"hasAvatar"`
	UpdatedAt  int64  `json:"updatedAt"`
}

// Reaction represents an emoji reaction on a message by a single sender.
type Reaction struct {
	SenderJID string `json:"senderJid"`
	Emoji     string `json:"emoji"`
	Timestamp int64  `json:"timestamp,omitempty"`
}

// LinkPreview holds cached OpenGraph/oEmbed metadata for a URL.
type LinkPreview struct {
	URL         string `json:"url"`
	Domain      string `json:"domain"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	SiteName    string `json:"siteName,omitempty"`
	ImageURL    string `json:"imageUrl,omitempty"`
	ImagePath   string `json:"-"`
	HasImage    bool   `json:"hasImage,omitempty"`
	FetchedAt   int64  `json:"fetchedAt"`
	// Size of the picture, read from the file when the preview is served; 0 when unknown. Not stored.
	ImageWidth  int `json:"imageWidth,omitempty"`
	ImageHeight int `json:"imageHeight,omitempty"`
}

// ReceiptDetail represents per-recipient delivery/read/played timestamps for a message.
type ReceiptDetail struct {
	UserJID     string `json:"userJid"`
	DisplayName string `json:"displayName,omitempty"`
	DeliveredAt int64  `json:"deliveredAt,omitempty"`
	ReadAt      int64  `json:"readAt,omitempty"`
	PlayedAt    int64  `json:"playedAt,omitempty"`
}

// ReactionDetail represents a single reaction with resolved sender display name.
type ReactionDetail struct {
	SenderJID   string `json:"senderJid"`
	DisplayName string `json:"displayName,omitempty"`
	Emoji       string `json:"emoji"`
	Timestamp   int64  `json:"timestamp,omitempty"`
}

// MessageInfo holds receipt and reaction details for the Message Info drawer.
type MessageInfo struct {
	ChatID    string           `json:"chatId"`
	MessageID string           `json:"messageId"`
	FromMe    bool             `json:"fromMe"`
	Timestamp int64            `json:"timestamp"`
	Status    string           `json:"status,omitempty"`
	Edited    bool             `json:"edited,omitempty"`
	Receipts  []ReceiptDetail  `json:"receipts"`
	Reactions []ReactionDetail `json:"reactions"`
}

// SearchHit represents a single FTS5 full-text message search match.
type SearchHit struct {
	ChatID     string `json:"chatId"`
	ChatName   string `json:"chatName"`
	MessageID  string `json:"messageId"`
	SenderName string `json:"senderName,omitempty"`
	Body       string `json:"body"`
	Timestamp  int64  `json:"timestamp"`
	FromMe     bool   `json:"fromMe"`
}

// Contact represents a cached WhatsApp contact and its last known presence.
type Contact struct {
	JID       string `json:"jid"`
	PushName  string `json:"pushName"`
	FullName  string `json:"fullName"`
	Online    bool   `json:"online"`
	LastSeen  int64  `json:"lastSeen"`
	UpdatedAt int64  `json:"updatedAt"`
}

// MediaRecord tracks lazy media attachment metadata and WhatsApp download descriptors.
type MediaRecord struct {
	MessageID     string `json:"messageId"`
	ChatID        string `json:"chatId"`
	Path          string `json:"-"`
	ThumbPath     string `json:"-"`
	Mime          string `json:"mime"`
	Size          int64  `json:"size"`
	Status        string `json:"status"` // pending, downloading, ready, error
	DirectPath    string `json:"-"`
	MediaURL      string `json:"-"`
	MediaKey      []byte `json:"-"`
	FileEncSHA256 []byte `json:"-"`
	FileSHA256    []byte `json:"-"`
	FileName      string `json:"fileName,omitempty"`
	Duration      int    `json:"duration,omitempty"`
	Width         int    `json:"width,omitempty"`
	Height        int    `json:"height,omitempty"`
	IsPTT         bool   `json:"isPtt,omitempty"`
	IsAnimated    bool   `json:"isAnimated,omitempty"`
	LastAccessed  int64  `json:"-"`
}

// Stats summarizes cached row counts for diagnostics and sync feedback.
type Stats struct {
	Chats    int `json:"chats"`
	Messages int `json:"messages"`
	Contacts int `json:"contacts"`
}
