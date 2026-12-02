// Package export downloads chat histories from Telegram and writes them in
// the exact JSON export format of Telegram Desktop (result.json plus media
// folders), following the same strategy as Telegram Desktop for large chats:
// a takeout session, history requested in ascending slices of 100 messages
// split by server-provided message ranges, media downloaded sequentially in
// message order, and output streamed to disk slice by slice. On top of that,
// exports are checkpointed after every slice and can be resumed.
//
// The data model and the serialization rules mirror Telegram Desktop's
// export code (Telegram/SourceFiles/export), reimplemented in Go.
package export

import (
	"strconv"

	"github.com/gotd/td/tg"
)

// PeerKind is the type of a peer.
type PeerKind uint8

// Peer kinds.
const (
	PeerNone PeerKind = iota
	PeerUser
	PeerChat
	PeerChannel
)

// PeerID identifies a user, basic group or channel.
type PeerID struct {
	Kind PeerKind
	ID   int64
}

// IsZero reports whether the ID is empty.
func (p PeerID) IsZero() bool { return p.Kind == PeerNone || p.ID == 0 }

// String formats the ID as in exports: "user123", "chat123", "channel123".
func (p PeerID) String() string {
	switch p.Kind {
	case PeerChat:
		return "chat" + strconv.FormatInt(p.ID, 10)
	case PeerChannel:
		return "channel" + strconv.FormatInt(p.ID, 10)
	}
	return "user" + strconv.FormatInt(p.ID, 10)
}

// Value encodes the ID like Telegram Desktop's PeerId::value (the type in
// the upper 16 bits of the bare ID).
func (p PeerID) Value() uint64 {
	switch p.Kind {
	case PeerChat:
		return uint64(p.ID) | 1<<48
	case PeerChannel:
		return uint64(p.ID) | 2<<48
	}
	return uint64(p.ID)
}

func peerFromTL(p tg.PeerClass) PeerID {
	switch p := p.(type) {
	case *tg.PeerUser:
		return PeerID{PeerUser, p.UserID}
	case *tg.PeerChat:
		return PeerID{PeerChat, p.ChatID}
	case *tg.PeerChannel:
		return PeerID{PeerChannel, p.ChannelID}
	}
	return PeerID{}
}

func userPeer(id int64) PeerID { return PeerID{PeerUser, id} }

// User is a parsed user.
type User struct {
	ID            int64
	FirstName     string
	LastName      string
	Phone         string
	Username      string
	IsBot         bool
	IsSelf        bool
	IsReplies     bool
	IsVerifyCodes bool
	AccessHash    int64
}

// Name returns "First Last" (either part may be empty).
func (u *User) Name() string {
	switch {
	case u.FirstName == "":
		return u.LastName
	case u.LastName == "":
		return u.FirstName
	}
	return u.FirstName + " " + u.LastName
}

// Chat is a parsed basic group, supergroup or channel.
type Chat struct {
	ID                  int64
	Title               string
	Username            string
	IsBroadcast         bool
	IsSupergroup        bool
	IsMonoforum         bool
	MigratedToChannelID int64
	Input               tg.InputPeerClass
}

// PeerID returns the peer ID of the chat.
func (c *Chat) PeerID() PeerID {
	if c.IsBroadcast || c.IsSupergroup {
		return PeerID{PeerChannel, c.ID}
	}
	return PeerID{PeerChat, c.ID}
}

// Peer is a user or a chat.
type Peer struct {
	User *User
	Chat *Chat
}

// Name returns the display name of the peer.
func (p *Peer) Name() string {
	if p.User != nil {
		return p.User.Name()
	}
	if p.Chat != nil {
		return p.Chat.Title
	}
	return ""
}

// Peers maps peer IDs to peers.
type Peers map[PeerID]*Peer

func (ps Peers) name(id PeerID) string {
	if p, ok := ps[id]; ok {
		return p.Name()
	}
	return ""
}

func (ps Peers) user(id int64) *User {
	if p, ok := ps[userPeer(id)]; ok && p.User != nil {
		return p.User
	}
	return &User{}
}

// SkipReason tells why a file was not downloaded.
type SkipReason uint8

// Skip reasons.
const (
	SkipNone SkipReason = iota
	SkipUnavailable
	SkipFileType
	SkipFileSize
	SkipDateLimits
)

// FileLocation is where a file can be downloaded from.
type FileLocation struct {
	DC       int
	Location tg.InputFileLocationClass
	// Key identifies the file content (same file in different messages).
	Key string
}

// File is a downloadable file.
type File struct {
	Location      *FileLocation
	Content       []byte // inline content (cached photo sizes, vCards)
	Size          int64
	SuggestedPath string
	RelativePath  string
	Skip          SkipReason
	// MessageID is the message the file belongs to (to refresh references).
	MessageID int
}

// Image is a picture with dimensions.
type Image struct {
	Width, Height int
	File          File
}

// Photo is a photo.
type Photo struct {
	ID        int64
	Date      int
	Image     Image
	Spoilered bool
}

// MediaType is a media category for download filtering.
type MediaType uint8

// Media types (bit flags), as in Telegram Desktop export settings.
const (
	MediaPhoto MediaType = 1 << iota
	MediaVideo
	MediaVoice
	MediaVideoMessage
	MediaSticker
	MediaGIF
	MediaFile

	MediaAll = MediaPhoto | MediaVideo | MediaVoice | MediaVideoMessage | MediaSticker | MediaGIF | MediaFile
)

// Document is a file, video, audio, sticker etc.
type Document struct {
	ID             int64
	Date           int
	Name           string
	Mime           string
	StickerEmoji   string
	SongPerformer  string
	SongTitle      string
	Width, Height  int
	Duration       int
	IsSticker      bool
	IsAnimated     bool
	IsVideoMessage bool
	IsVoiceMessage bool
	IsVideoFile    bool
	IsAudioFile    bool
	Spoilered      bool
	File           File
	Thumb          Image
}

// MediaType returns the download category of the document.
func (d *Document) MediaType() MediaType {
	switch {
	case d.IsSticker:
		return MediaSticker
	case d.IsVideoMessage:
		return MediaVideoMessage
	case d.IsVoiceMessage:
		return MediaVoice
	case d.IsAnimated:
		return MediaGIF
	case d.IsVideoFile:
		return MediaVideo
	}
	return MediaFile
}

// SharedContact is a contact card.
type SharedContact struct {
	UserID    int64
	FirstName string
	LastName  string
	Phone     string
	VCard     File
}

// Media is the attachment of a message. At most one of the pointers is set;
// media without downloadable files are serialized by Write.
type Media struct {
	Photo       *Photo
	Document    *Document
	Contact     *SharedContact
	Write       func(s *messageWriter)
	Unsupported bool
	TTL         int
}

func (m *Media) mainFile() *File {
	switch {
	case m.Photo != nil:
		return &m.Photo.Image.File
	case m.Document != nil:
		return &m.Document.File
	case m.Contact != nil:
		return &m.Contact.VCard
	}
	return nil
}

// Action is a parsed service message action.
type Action struct {
	// Photo is set for actions carrying a photo (new group photo, suggested
	// profile photo).
	Photo *Photo
	Write func(s *messageWriter)
}

// TextType is the type of a text part (message entity).
type TextType uint8

// Text part types.
const (
	TextPlain TextType = iota
	TextUnknown
	TextMention
	TextHashtag
	TextBotCommand
	TextURL
	TextEmail
	TextBold
	TextItalic
	TextCode
	TextPre
	TextTextURL
	TextMentionName
	TextPhone
	TextCashtag
	TextUnderline
	TextStrike
	TextBlockquote
	TextBankCard
	TextTonAddress
	TextSpoiler
	TextCustomEmoji
)

// TextPart is a piece of message text with formatting.
type TextPart struct {
	Type       TextType
	Text       string
	Additional string
}

// unavailableEmoji is written for custom emoji that could not be resolved.
const unavailableEmoji = "(unavailable)"

// ReactionType is the type of a reaction.
type ReactionType uint8

// Reaction types.
const (
	ReactionEmpty ReactionType = iota
	ReactionEmoji
	ReactionCustomEmoji
	ReactionPaid
)

// RecentReaction is one recent reactor.
type RecentReaction struct {
	Peer PeerID
	Date int
}

// Reaction is a reaction with its count.
type Reaction struct {
	Type       ReactionType
	Emoji      string
	DocumentID string
	Count      int
	Recent     []RecentReaction
}

// Button is an inline keyboard button.
type Button struct {
	Type        string
	Text        string
	Data        []byte
	ForwardText string
	ButtonID    int
	IsCallback  bool
}

// Message is a parsed message.
type Message struct {
	ID                int
	Date              int
	Edited            int
	Out               bool
	PeerID            PeerID
	FromID            PeerID
	ReplyToMsgID      int
	ReplyToPeerID     PeerID
	ForwardedFromID   PeerID
	ForwardedFromName string
	SavedFromChatID   PeerID
	Signature         string
	ViaBotID          int64
	Media             Media
	Action            *Action
	Text              []TextPart
	Buttons           [][]Button
	Reactions         []Reaction
}

// DialogInfo describes an exported chat.
type DialogInfo struct {
	Kind       string // "personal_chat", "private_supergroup", ...
	Name       string
	PeerID     PeerID
	Input      tg.InputPeerClass
	MigratedIn tg.InputPeerClass // basic group the supergroup was migrated from
	// Splits are indexes into the server message ranges; negative values
	// refer to the migrated basic group (index - len(ranges)).
	Splits []int
}

// mediaCounters number auto-named files, per chat.
type mediaCounters struct {
	Photos   int `json:"photos"`
	Audios   int `json:"audios"`
	Videos   int `json:"videos"`
	Files    int `json:"files"`
	Contacts int `json:"contacts"`
}
