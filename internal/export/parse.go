package export

import (
	"bytes"
	"math"
	"strconv"
	"unicode/utf16"

	"github.com/gotd/td/tg"
)

// migratedIDShift is added to message IDs of the basic group a supergroup
// was migrated from, so that both histories fit into one ID space.
const migratedIDShift = -1_000_000_000

// parser converts Telegram API objects into the export model. It keeps the
// per-chat counters used to auto-name files, so messages must be parsed in
// export order.
type parser struct {
	counters *mediaCounters
	selfID   int64
	folder   string // media folder relative to the export root
	botID    int64
	phone    func(string) string
}

func (p *parser) formatPhone(phone string) string {
	if p.phone == nil {
		return phone
	}
	return p.phone(phone)
}

// parsePeers parses the users and chats attached to a response.
func parsePeers(users []tg.UserClass, chats []tg.ChatClass) Peers {
	peers := make(Peers, len(users)+len(chats))
	for _, u := range users {
		parsed := parseUser(u)
		peers[userPeer(parsed.ID)] = &Peer{User: parsed}
	}
	for _, c := range chats {
		parsed := parseChat(c)
		peers[parsed.PeerID()] = &Peer{Chat: parsed}
	}
	return peers
}

func parseUser(u tg.UserClass) *User {
	switch u := u.(type) {
	case *tg.User:
		return &User{
			ID:            u.ID,
			FirstName:     u.FirstName,
			LastName:      u.LastName,
			Phone:         u.Phone,
			Username:      u.Username,
			IsBot:         u.BotInfoVersion != 0,
			IsSelf:        u.Self,
			IsReplies:     !u.Self && u.ID == 1271266957,
			IsVerifyCodes: !u.Self && u.ID == 489000,
			AccessHash:    u.AccessHash,
		}
	case *tg.UserEmpty:
		return &User{ID: u.ID}
	}
	return &User{}
}

func parseChat(c tg.ChatClass) *Chat {
	switch c := c.(type) {
	case *tg.Chat:
		chat := &Chat{ID: c.ID, Title: c.Title, Input: &tg.InputPeerChat{ChatID: c.ID}}
		if to, ok := c.GetMigratedTo(); ok {
			if ch, ok := to.(*tg.InputChannel); ok {
				chat.MigratedToChannelID = ch.ChannelID
			}
		}
		return chat
	case *tg.ChatEmpty:
		return &Chat{ID: c.ID, Input: &tg.InputPeerChat{ChatID: c.ID}}
	case *tg.ChatForbidden:
		return &Chat{ID: c.ID, Title: c.Title, Input: &tg.InputPeerChat{ChatID: c.ID}}
	case *tg.Channel:
		return &Chat{
			ID:           c.ID,
			Title:        c.Title,
			Username:     c.Username,
			IsBroadcast:  c.Broadcast,
			IsSupergroup: c.Megagroup,
			IsMonoforum:  c.Monoforum,
			Input:        &tg.InputPeerChannel{ChannelID: c.ID, AccessHash: c.AccessHash},
		}
	case *tg.ChannelForbidden:
		return &Chat{
			ID:           c.ID,
			Title:        c.Title,
			IsBroadcast:  c.Broadcast,
			IsSupergroup: c.Megagroup,
			IsMonoforum:  c.Monoforum,
			Input:        &tg.InputPeerChannel{ChannelID: c.ID, AccessHash: c.AccessHash},
		}
	case *tg.Community:
		return &Chat{ID: c.ID, Title: c.Title, Input: &tg.InputPeerChannel{ChannelID: c.ID, AccessHash: c.AccessHash}}
	case *tg.CommunityForbidden:
		return &Chat{ID: c.ID, Title: c.Title, Input: &tg.InputPeerChannel{ChannelID: c.ID, AccessHash: c.AccessHash}}
	}
	return &Chat{}
}

// parseText splits text into parts by its entities. Entity offsets are in
// UTF-16 code units.
func parseText(text string, entities []tg.MessageEntityClass) []TextPart {
	units := utf16.Encode([]rune(text))
	size := len(units)
	mid := func(offset, length int) string { return string(utf16.Decode(units[offset : offset+length])) }

	var result []TextPart
	offset := 0
	addText := func(till int) {
		if till > offset {
			result = append(result, TextPart{Type: TextPlain, Text: mid(offset, till-offset)})
			offset = till
		}
	}
	for _, e := range entities {
		start, length := e.GetOffset(), e.GetLength()
		if start < offset || length <= 0 || start+length > size {
			continue
		}
		addText(start)
		part := TextPart{Type: TextUnknown, Text: mid(start, length)}
		switch e := e.(type) {
		case *tg.MessageEntityMention:
			part.Type = TextMention
		case *tg.MessageEntityHashtag:
			part.Type = TextHashtag
		case *tg.MessageEntityBotCommand:
			part.Type = TextBotCommand
		case *tg.MessageEntityURL:
			part.Type = TextURL
		case *tg.MessageEntityEmail:
			part.Type = TextEmail
		case *tg.MessageEntityBold:
			part.Type = TextBold
		case *tg.MessageEntityItalic:
			part.Type = TextItalic
		case *tg.MessageEntityCode:
			part.Type = TextCode
		case *tg.MessageEntityPre:
			part.Type, part.Additional = TextPre, e.Language
		case *tg.MessageEntityTextURL:
			part.Type, part.Additional = TextTextURL, e.URL
		case *tg.MessageEntityMentionName:
			part.Type, part.Additional = TextMentionName, strconv.FormatInt(e.UserID, 10)
		case *tg.InputMessageEntityMentionName:
			part.Type = TextMentionName
		case *tg.MessageEntityPhone:
			part.Type = TextPhone
		case *tg.MessageEntityCashtag:
			part.Type = TextCashtag
		case *tg.MessageEntityUnderline:
			part.Type = TextUnderline
		case *tg.MessageEntityStrike:
			part.Type = TextStrike
		case *tg.MessageEntityBlockquote:
			part.Type = TextBlockquote
			if e.Collapsed {
				part.Additional = "1"
			}
		case *tg.MessageEntityBankCard:
			part.Type = TextBankCard
		case *tg.MessageEntityTonAddress:
			part.Type = TextTonAddress
		case *tg.MessageEntitySpoiler:
			part.Type = TextSpoiler
		case *tg.MessageEntityCustomEmoji:
			part.Type, part.Additional = TextCustomEmoji, strconv.FormatInt(e.DocumentID, 10)
		}
		result = append(result, part)
		offset = start + length
	}
	addText(size)
	return result
}

func parseTextWithEntities(t tg.TextWithEntities) []TextPart {
	return parseText(t.Text, t.Entities)
}

// photoSizeInfo extracts dimensions and size of a usable photo size.
func photoSizeInfo(size tg.PhotoSizeClass) (typ string, w, h int, bytesSize int64, content []byte, ok bool) {
	switch s := size.(type) {
	case *tg.PhotoSize:
		return s.Type, s.W, s.H, int64(s.Size), nil, true
	case *tg.PhotoCachedSize:
		return s.Type, s.W, s.H, int64(len(s.Bytes)), s.Bytes, true
	case *tg.PhotoSizeProgressive:
		if len(s.Sizes) == 0 {
			return "", 0, 0, 0, nil, false
		}
		return s.Type, s.W, s.H, int64(s.Sizes[len(s.Sizes)-1]), nil, true
	}
	return "", 0, 0, 0, nil, false
}

func parsePhoto(photo tg.PhotoClass, suggestedPath string) *Photo {
	result := &Photo{}
	switch p := photo.(type) {
	case *tg.Photo:
		result.ID = p.ID
		result.Date = p.Date
		result.Image.File.SuggestedPath = suggestedPath
		var maxArea int64
		for _, size := range p.Sizes {
			typ, w, h, n, content, ok := photoSizeInfo(size)
			if !ok {
				continue
			}
			if area := int64(w) * int64(h); area > maxArea {
				result.Image.Width, result.Image.Height = w, h
				result.Image.File.Location = &FileLocation{
					DC: p.DCID,
					Location: &tg.InputPhotoFileLocation{
						ID: p.ID, AccessHash: p.AccessHash,
						FileReference: p.FileReference, ThumbSize: typ,
					},
					Key: "p" + strconv.FormatInt(p.ID, 10) + ":" + typ,
				}
				result.Image.File.Content = content
				result.Image.File.Size = n
				maxArea = area
			}
		}
	case *tg.PhotoEmpty:
		result.ID = p.ID
	}
	return result
}

func parseAttributes(d *Document, attributes []tg.DocumentAttributeClass) {
	for _, a := range attributes {
		switch a := a.(type) {
		case *tg.DocumentAttributeImageSize:
			d.Width, d.Height = a.W, a.H
		case *tg.DocumentAttributeAnimated:
			d.IsAnimated = true
		case *tg.DocumentAttributeSticker:
			d.IsSticker = true
			d.StickerEmoji = a.Alt
		case *tg.DocumentAttributeCustomEmoji:
			d.IsSticker = true
			d.StickerEmoji = a.Alt
		case *tg.DocumentAttributeVideo:
			if a.RoundMessage {
				d.IsVideoMessage = true
			} else {
				d.IsVideoFile = true
			}
			d.Width, d.Height = a.W, a.H
			d.Duration = int(a.Duration)
		case *tg.DocumentAttributeAudio:
			if a.Voice {
				d.IsVoiceMessage = true
			} else {
				d.IsAudioFile = true
			}
			d.SongPerformer = a.Performer
			d.SongTitle = a.Title
			d.Duration = a.Duration
		case *tg.DocumentAttributeFilename:
			d.Name = a.FileName
		}
	}
}

// documentName returns the file name of a document, generating one for
// unnamed documents.
func (p *parser) documentName(d *Document, date int) string {
	if d.Name != "" {
		return d.Name
	}
	ext := mimeExtension(d.Mime)
	switch {
	case d.IsVoiceMessage:
		p.counters.Audios++
		ext = ".ogg"
		if equalFoldASCII(d.Mime, "audio/mp3") {
			ext = ".mp3"
		}
		return "audio_" + strconv.Itoa(p.counters.Audios) + fileNameDatePart(date) + ext
	case d.IsVideoFile:
		p.counters.Videos++
		if ext == "" {
			ext = ".mov"
		}
		return "video_" + strconv.Itoa(p.counters.Videos) + fileNameDatePart(date) + ext
	}
	p.counters.Files++
	if ext == "" {
		ext = ".unknown"
	}
	return "file_" + strconv.Itoa(p.counters.Files) + fileNameDatePart(date) + ext
}

func equalFoldASCII(a, b string) bool { return bytes.EqualFold([]byte(a), []byte(b)) }

func documentFolder(d *Document) string {
	switch {
	case d.IsVideoFile:
		return "video_files"
	case d.IsAnimated:
		return "animations"
	case d.IsSticker:
		return "stickers"
	case d.IsVoiceMessage:
		return "voice_messages"
	case d.IsVideoMessage:
		return "round_video_messages"
	}
	return "files"
}

func (p *parser) parseDocument(doc tg.DocumentClass, date int) *Document {
	result := &Document{}
	switch d := doc.(type) {
	case *tg.Document:
		result.ID = d.ID
		result.Date = d.Date
		result.Mime = d.MimeType
		parseAttributes(result, d.Attributes)
		result.File.Size = d.Size
		result.File.Location = &FileLocation{
			DC: d.DCID,
			Location: &tg.InputDocumentFileLocation{
				ID: d.ID, AccessHash: d.AccessHash, FileReference: d.FileReference,
			},
			Key: "d" + strconv.FormatInt(d.ID, 10) + ":",
		}
		result.File.SuggestedPath = p.folder + documentFolder(result) + "/" +
			sanitizeFileName(p.documentName(result, date))
		result.Thumb = parseDocumentThumb(d, result.File.SuggestedPath)
	case *tg.DocumentEmpty:
		result.ID = d.ID
	}
	return result
}

func parseDocumentThumb(d *tg.Document, documentPath string) Image {
	var (
		best     tg.PhotoSizeClass
		bestArea = -1
	)
	for _, size := range d.Thumbs {
		area := 0
		switch s := size.(type) {
		case *tg.PhotoSize:
			area = s.W * s.H
		case *tg.PhotoCachedSize:
			area = s.W * s.H
		case *tg.PhotoSizeProgressive:
			area = s.W * s.H
		}
		if area > bestArea {
			best, bestArea = size, area
		}
	}
	if best == nil {
		return Image{}
	}
	typ, w, h, n, content, ok := photoSizeInfo(best)
	if !ok {
		return Image{}
	}
	return Image{
		Width: w, Height: h,
		File: File{
			Location: &FileLocation{
				DC: d.DCID,
				Location: &tg.InputDocumentFileLocation{
					ID: d.ID, AccessHash: d.AccessHash,
					FileReference: d.FileReference, ThumbSize: typ,
				},
				Key: "d" + strconv.FormatInt(d.ID, 10) + ":" + typ,
			},
			Content:       content,
			Size:          n,
			SuggestedPath: documentPath + "_thumb.jpg",
		},
	}
}

func (p *parser) nextPhotoPath(date int) string {
	p.counters.Photos++
	return p.folder + "photos/photo_" + strconv.Itoa(p.counters.Photos) + fileNameDatePart(date) + ".jpg"
}

func (p *parser) parseMedia(media tg.MessageMediaClass, date int) Media {
	var result Media
	switch m := media.(type) {
	case *tg.MessageMediaPhoto:
		photo := &Photo{}
		if ph, ok := m.GetPhoto(); ok {
			photo = parsePhoto(ph, p.nextPhotoPath(date))
		}
		photo.Spoilered = m.Spoiler
		if ttl, ok := m.GetTTLSeconds(); ok {
			result.TTL = ttl
			photo.Image.File = File{}
		}
		result.Photo = photo
	case *tg.MessageMediaGeo:
		result.Write = writeGeo(parseGeo(m.Geo))
	case *tg.MessageMediaContact:
		c := &SharedContact{
			UserID:    m.UserID,
			FirstName: m.FirstName,
			LastName:  m.LastName,
			Phone:     p.formatPhone(m.PhoneNumber),
		}
		if m.Vcard != "" {
			p.counters.Contacts++
			c.VCard = File{
				Content:       []byte(m.Vcard),
				Size:          int64(len(m.Vcard)),
				SuggestedPath: p.folder + "contacts/contact_" + strconv.Itoa(p.counters.Contacts) + ".vcard",
			}
		}
		result.Contact = c
	case *tg.MessageMediaUnsupported:
		result.Unsupported = true
	case *tg.MessageMediaDocument:
		doc := &Document{}
		if d, ok := m.GetDocument(); ok {
			doc = p.parseDocument(d, date)
		}
		if ttl, ok := m.GetTTLSeconds(); ok {
			result.TTL = ttl
			doc.File = File{}
		}
		doc.Spoilered = m.Spoiler
		result.Document = doc
	case *tg.MessageMediaVenue:
		result.Write = writeVenue(parseGeo(m.Geo), m.Title, m.Address)
	case *tg.MessageMediaGame:
		result.Write = writeGame(m.Game, p.botID)
	case *tg.MessageMediaInvoice:
		receipt, _ := m.GetReceiptMsgID()
		result.Write = writeInvoice(m.Title, m.Description, m.TotalAmount, m.Currency, receipt)
	case *tg.MessageMediaGeoLive:
		result.Write = writeGeo(parseGeo(m.Geo))
		result.TTL = m.Period
	case *tg.MessageMediaPoll:
		result.Write = writePoll(m)
	case *tg.MessageMediaToDo:
		result.Write = writeTodo(m.Todo)
	case *tg.MessageMediaGiveaway:
		result.Write = writeGiveaway(m)
	case *tg.MessageMediaGiveawayResults:
		result.Write = writeGiveawayResults(m)
	case *tg.MessageMediaPaidMedia:
		for _, extended := range m.ExtendedMedia {
			if e, ok := extended.(*tg.MessageExtendedMedia); ok {
				// Parsed for the side effect on file numbering only.
				p.parseMedia(e.Media, date)
			}
		}
		stars := m.StarsAmount
		result.Write = func(s *messageWriter) { s.pushInt("paid_stars_amount", stars) }
	}
	return result
}

// parseMessage converts a message. Peers are those of the same response.
func (p *parser) parseMessage(msg tg.MessageClass, peers Peers) Message {
	var result Message
	result.ID = msg.GetID()

	type common interface {
		GetDate() int
		GetOut() bool
		GetPeerID() tg.PeerClass
		GetFromID() (tg.PeerClass, bool)
		GetReplyTo() (tg.MessageReplyHeaderClass, bool)
	}
	if c, ok := msg.(common); ok {
		result.Date = c.GetDate()
		result.Out = c.GetOut()
		result.PeerID = peerFromTL(c.GetPeerID())
		if from, ok := c.GetFromID(); ok {
			result.FromID = peerFromTL(from)
		} else {
			result.FromID = result.PeerID
		}
		if reply, ok := c.GetReplyTo(); ok {
			if h, ok := reply.(*tg.MessageReplyHeader); ok {
				if id, ok := h.GetReplyToMsgID(); ok {
					result.ReplyToMsgID = id
					if peer, ok := h.GetReplyToPeerID(); ok {
						result.ReplyToPeerID = peerFromTL(peer)
					}
					if result.ReplyToPeerID == result.PeerID {
						result.ReplyToPeerID = PeerID{}
					}
				}
			}
		}
	}

	switch m := msg.(type) {
	case *tg.Message:
		if edit, ok := m.GetEditDate(); ok {
			result.Edited = edit
		}
		if fwd, ok := m.GetFwdFrom(); ok {
			if from, ok := fwd.GetFromID(); ok {
				result.ForwardedFromID = peerFromTL(from)
			}
			result.ForwardedFromName = fwd.FromName
			if saved, ok := fwd.GetSavedFromPeer(); ok {
				result.SavedFromChatID = peerFromTL(saved)
			}
		}
		result.Signature = m.PostAuthor
		result.ViaBotID = m.ViaBotID
		if media, ok := m.GetMedia(); ok {
			switch {
			case result.ViaBotID != 0:
				p.botID = result.ViaBotID
			case result.ForwardedFromID.Kind == PeerUser:
				p.botID = result.ForwardedFromID.ID
			case result.FromID.Kind == PeerUser:
				p.botID = result.FromID.ID
			default:
				p.botID = 0
			}
			result.Media = p.parseMedia(media, result.Date)
			if result.Media.TTL != 0 && !m.Out {
				if f := result.Media.mainFile(); f != nil {
					*f = File{}
				}
				if result.Media.Document != nil {
					result.Media.Document.Thumb.File = File{}
				}
			}
			p.botID = 0
		}
		if markup, ok := m.GetReplyMarkup(); ok {
			if inline, ok := markup.(*tg.ReplyInlineMarkup); ok {
				result.Buttons = parseButtons(inline)
			}
		}
		result.Text = parseText(m.Message, m.Entities)
		if reactions, ok := m.GetReactions(); ok {
			result.Reactions = parseReactions(reactions)
		}
	case *tg.MessageService:
		result.Action = p.parseAction(m.Action, result.Date, peers)
	}
	setMessageID(&result)
	return result
}

// setMessageID records the owning message in all files, for reference
// refreshing.
func setMessageID(m *Message) {
	for _, f := range m.files() {
		f.MessageID = m.ID
	}
}

// files returns the downloadable files of the message in download order.
func (m *Message) files() []*File {
	var files []*File
	if m.Action != nil && m.Action.Photo != nil {
		files = append(files, &m.Action.Photo.Image.File)
	} else if f := m.Media.mainFile(); f != nil {
		files = append(files, f)
	}
	if d := m.Media.Document; d != nil && d.Thumb.Width > 0 {
		files = append(files, &d.Thumb.File)
	}
	return files
}

func parseButtons(markup *tg.ReplyInlineMarkup) [][]Button {
	var rows [][]Button
	for _, r := range markup.Rows {
		var row []Button
		for _, b := range r.Buttons {
			btn := Button{Text: b.Text}
			switch t := b.Type.(type) {
			case *tg.InlineButtonTypeURL:
				btn.Type, btn.Data = "url", []byte(t.URL)
			case *tg.InlineButtonTypeURLAuth:
				btn.Type, btn.Data = "auth", []byte(t.URL)
				btn.ForwardText, btn.ButtonID = t.FwdText, t.ButtonID
			case *tg.InlineButtonTypeWebView:
				btn.Type, btn.Data = "web_view", []byte(t.URL)
			case *tg.InlineButtonTypeCallback:
				btn.Type, btn.Data, btn.IsCallback = "callback", t.Data, true
				if t.RequiresPassword {
					btn.Type = "callback_with_password"
				}
			case *tg.InlineButtonTypeGame:
				btn.Type = "game"
			case *tg.InlineButtonTypeBuy:
				btn.Type = "buy"
			case *tg.InlineButtonTypeSwitchInline:
				btn.Type, btn.Data = "switch_inline", []byte(t.Query)
				if t.SamePeer {
					btn.Type = "switch_inline_same"
				}
			case *tg.InlineButtonTypeUserProfile:
				btn.Type, btn.Data = "user_profile", []byte(strconv.FormatInt(t.UserID, 10))
			case *tg.InlineButtonTypeCopy:
				btn.Type, btn.Data = "copy_text", []byte(t.CopyText)
			case *tg.InlineButtonTypeDisabled:
				btn.Type = "disabled"
			default:
				continue
			}
			row = append(row, btn)
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	return rows
}

func parseReaction(r tg.ReactionClass) Reaction {
	switch r := r.(type) {
	case *tg.ReactionEmoji:
		return Reaction{Type: ReactionEmoji, Emoji: r.Emoticon}
	case *tg.ReactionCustomEmoji:
		return Reaction{Type: ReactionCustomEmoji, DocumentID: strconv.FormatInt(r.DocumentID, 10)}
	case *tg.ReactionPaid:
		return Reaction{Type: ReactionPaid}
	}
	return Reaction{Type: ReactionEmpty}
}

func reactionKey(r Reaction) string {
	switch r.Type {
	case ReactionEmoji:
		return reactionTypeNames[r.Type] + r.Emoji
	case ReactionCustomEmoji:
		return reactionTypeNames[r.Type] + r.DocumentID
	}
	return reactionTypeNames[r.Type]
}

func parseReactions(data tg.MessageReactions) []Reaction {
	index := map[string]int{}
	var list []Reaction
	for _, single := range data.Results {
		r := parseReaction(single.Reaction)
		r.Count = single.Count
		key := reactionKey(r)
		if _, ok := index[key]; !ok {
			index[key] = len(list)
			list = append(list, r)
		}
	}
	for _, single := range data.RecentReactions {
		r := parseReaction(single.Reaction)
		key := reactionKey(r)
		i, ok := index[key]
		if !ok {
			i = len(list)
			index[key] = i
			list = append(list, r)
		}
		list[i].Recent = append(list[i].Recent, RecentReaction{Peer: peerFromTL(single.PeerID), Date: single.Date})
	}
	return list
}

type geoPoint struct {
	lat, long float64
	valid     bool
}

func parseGeo(g tg.GeoPointClass) geoPoint {
	if p, ok := g.(*tg.GeoPoint); ok {
		if math.Abs(p.Lat) <= 90 && math.Abs(p.Long) <= 180 {
			return geoPoint{p.Lat, p.Long, true}
		}
	}
	return geoPoint{}
}
