package export

import (
	"encoding/base64"
	"strconv"
)

// messageWriter accumulates the fields of one serialized message. Service
// actions and media without files serialize themselves through it.
type messageWriter struct {
	ctx    *jsonCtx
	msg    *Message
	peers  Peers
	domain string // internal links domain, e.g. "https://t.me/"
	values []kv
}

func (s *messageWriter) pushBare(key string, value []byte) {
	if len(value) > 0 {
		s.values = append(s.values, kv{key, value})
	}
}

// pushStr pushes a non-empty string.
func (s *messageWriter) pushStr(key, value string) {
	if value != "" {
		s.pushBare(key, jsonString(value))
	}
}

func (s *messageWriter) pushInt(key string, v int64)   { s.pushBare(key, jsonInt(v)) }
func (s *messageWriter) pushUint(key string, v uint64) { s.pushBare(key, jsonUint(v)) }
func (s *messageWriter) pushBool(key string, v bool)   { s.pushBare(key, jsonBool(v)) }

func (s *messageWriter) pushPeer(key string, p PeerID) {
	s.pushBare(key, jsonString(p.String()))
}

func (s *messageWriter) peerName(p PeerID) []byte { return stringAllowNull(s.peers.name(p)) }

func (s *messageWriter) userName(id int64) []byte { return stringAllowNull(s.peers.user(id).Name()) }

func (s *messageWriter) pushFrom(label string) {
	if !s.msg.FromID.IsZero() {
		s.pushBare(label, s.peerName(s.msg.FromID))
		s.pushPeer(label+"_id", s.msg.FromID)
	}
}

func (s *messageWriter) pushActor() { s.pushFrom("actor") }

func (s *messageWriter) pushAction(action string) { s.pushStr("action", action) }

func (s *messageWriter) pushReplyTo(label string) {
	if s.msg.ReplyToMsgID != 0 {
		s.pushInt(label, int64(s.msg.ReplyToMsgID))
		if !s.msg.ReplyToPeerID.IsZero() {
			s.pushPeer("reply_to_peer_id", s.msg.ReplyToPeerID)
		}
	}
}

func (s *messageWriter) pushUserNames(ids []int64, label string) {
	list := make([][]byte, 0, len(ids))
	for _, id := range ids {
		list = append(list, s.userName(id))
	}
	s.pushBare(label, serializeArray(s.ctx, list))
}

func (s *messageWriter) pushTTL(label string) {
	if s.msg.Media.TTL != 0 {
		s.pushInt(label, int64(s.msg.Media.TTL))
	}
}

// pushPrice pushes a stars/TON amount; the parts are written as strings.
func (s *messageWriter) pushPrice(p creditsAmount) {
	s.pushStr("price_amount_whole", strconv.FormatInt(p.whole, 10))
	s.pushStr("price_amount_nano", strconv.FormatInt(p.nano, 10))
	if p.ton {
		s.pushStr("price_currency", "TON")
	} else {
		s.pushStr("price_currency", "Stars")
	}
}

func (s *messageWriter) pushPath(f *File, label string) {
	var value string
	switch f.Skip {
	case SkipUnavailable:
		value = "(File unavailable, please try again later)"
	case SkipFileSize:
		value = "(File exceeds maximum size. Change data exporting settings to download.)"
	case SkipFileType:
		value = "(File not included. Change data exporting settings to download.)"
	case SkipNone:
		value = f.RelativePath
	}
	s.pushStr(label, value)
}

func (s *messageWriter) pushPhoto(img *Image) {
	s.pushPath(&img.File, "photo")
	s.pushInt("photo_file_size", img.File.Size)
	if img.Width != 0 && img.Height != 0 {
		s.pushInt("width", int64(img.Width))
		s.pushInt("height", int64(img.Height))
	}
}

func (s *messageWriter) pushSpoiler(spoilered bool) {
	if spoilered {
		s.pushBool("media_spoiler", true)
	}
}

// serializeMessage serializes a message at the current depth.
func serializeMessage(ctx *jsonCtx, m *Message, peers Peers, domain string) []byte {
	if m.Media.Unsupported {
		return serializeObject(ctx, []kv{
			{"id", jsonInt(int64(m.ID))},
			{"type", jsonString("unsupported")},
		})
	}
	kind := "message"
	if m.Action != nil {
		kind = "service"
	}
	s := &messageWriter{ctx: ctx, msg: m, peers: peers, domain: domain, values: []kv{
		{"id", jsonInt(int64(m.ID))},
		{"type", jsonString(kind)},
		{"date", jsonDate(m.Date)},
		{"date_unixtime", jsonDateRaw(m.Date)},
	}}
	ctx.push()
	if m.Edited != 0 {
		s.pushBare("edited", jsonDate(m.Edited))
		s.pushBare("edited_unixtime", jsonDateRaw(m.Edited))
	}

	if m.Action != nil {
		if m.Action.Write != nil {
			m.Action.Write(s)
		}
	} else {
		s.pushFrom("from")
		s.pushStr("author", m.Signature)
		if !m.ForwardedFromID.IsZero() {
			s.pushBare("forwarded_from", s.peerName(m.ForwardedFromID))
			s.pushPeer("forwarded_from_id", m.ForwardedFromID)
		} else if m.ForwardedFromName != "" {
			s.pushBare("forwarded_from", stringAllowNull(m.ForwardedFromName))
		}
		if !m.SavedFromChatID.IsZero() {
			s.pushBare("saved_from", s.peerName(m.SavedFromChatID))
		}
		s.pushReplyTo("reply_to_message_id")
		if m.ViaBotID != 0 {
			if u := peers.user(m.ViaBotID); u.Username != "" {
				s.pushStr("via_bot", "@"+u.Username)
			}
		}
	}

	s.writeMedia()

	s.pushBare("text", serializeText(ctx, m.Text, false))
	s.pushBare("text_entities", serializeText(ctx, m.Text, true))

	if len(m.Buttons) > 0 {
		s.writeButtons()
	}
	if len(m.Reactions) > 0 {
		s.writeReactions()
	}

	ctx.pop()
	return serializeObject(ctx, s.values)
}

func (s *messageWriter) writeMedia() {
	media := &s.msg.Media
	switch {
	case media.Photo != nil:
		s.pushPhoto(&media.Photo.Image)
		s.pushSpoiler(media.Photo.Spoilered)
		s.pushTTL("self_destruct_period_seconds")
	case media.Document != nil:
		d := media.Document
		s.pushPath(&d.File, "file")
		s.pushStr("file_name", d.Name)
		s.pushInt("file_size", d.File.Size)
		if d.Thumb.Width > 0 {
			s.pushPath(&d.Thumb.File, "thumbnail")
			s.pushInt("thumbnail_file_size", d.Thumb.File.Size)
		}
		switch {
		case d.IsSticker:
			s.pushStr("media_type", "sticker")
			s.pushStr("sticker_emoji", d.StickerEmoji)
		case d.IsVideoMessage:
			s.pushStr("media_type", "video_message")
		case d.IsVoiceMessage:
			s.pushStr("media_type", "voice_message")
		case d.IsAnimated:
			s.pushStr("media_type", "animation")
		case d.IsVideoFile:
			s.pushStr("media_type", "video_file")
		case d.IsAudioFile:
			s.pushStr("media_type", "audio_file")
			s.pushStr("performer", d.SongPerformer)
			s.pushStr("title", d.SongTitle)
		}
		s.pushStr("mime_type", d.Mime)
		if d.Duration != 0 {
			s.pushInt("duration_seconds", int64(d.Duration))
		}
		if d.Width != 0 && d.Height != 0 {
			s.pushInt("width", int64(d.Width))
			s.pushInt("height", int64(d.Height))
		}
		s.pushSpoiler(d.Spoilered)
		s.pushTTL("self_destruct_period_seconds")
	case media.Contact != nil:
		c := media.Contact
		s.pushBare("contact_information", serializeObject(s.ctx, []kv{
			{"first_name", jsonString(c.FirstName)},
			{"last_name", jsonString(c.LastName)},
			{"phone_number", jsonString(c.Phone)},
		}))
		if len(c.VCard.Content) > 0 {
			s.pushPath(&c.VCard, "contact_vcard")
			s.pushInt("contact_vcard_file_size", c.VCard.Size)
		}
	case media.Write != nil:
		media.Write(s)
	}
}

func (s *messageWriter) writeButtons() {
	ctx := s.ctx
	ctx.push()
	rows := make([][]byte, 0, len(s.msg.Buttons))
	for _, row := range s.msg.Buttons {
		ctx.push()
		buttons := make([][]byte, 0, len(row))
		for _, b := range row {
			pairs := []kv{{"type", jsonString(b.Type)}}
			if b.Text != "" {
				pairs = append(pairs, kv{"text", jsonString(b.Text)})
			}
			if len(b.Data) > 0 {
				if b.IsCallback {
					pairs = append(pairs,
						kv{"dataBase64", jsonString(base64.RawURLEncoding.EncodeToString(b.Data))},
						kv{"data", jsonString("")})
				} else {
					pairs = append(pairs, kv{"data", jsonString(string(b.Data))})
				}
			}
			if b.ForwardText != "" {
				pairs = append(pairs, kv{"forward_text", jsonString(b.ForwardText)})
			}
			if b.ButtonID != 0 {
				pairs = append(pairs, kv{"button_id", jsonInt(int64(b.ButtonID))})
			}
			buttons = append(buttons, serializeObject(ctx, pairs))
		}
		ctx.pop()
		rows = append(rows, serializeArray(ctx, buttons))
	}
	ctx.pop()
	s.pushBare("inline_bot_buttons", serializeArray(ctx, rows))
}

var reactionTypeNames = map[ReactionType]string{
	ReactionEmpty:       "empty",
	ReactionEmoji:       "emoji",
	ReactionCustomEmoji: "custom_emoji",
	ReactionPaid:        "paid",
}

func (s *messageWriter) writeReactions() {
	ctx := s.ctx
	ctx.push()
	list := make([][]byte, 0, len(s.msg.Reactions))
	for _, r := range s.msg.Reactions {
		ctx.push()
		pairs := []kv{
			{"type", jsonString(reactionTypeNames[r.Type])},
			{"count", jsonInt(int64(r.Count))},
		}
		switch r.Type {
		case ReactionEmoji:
			pairs = append(pairs, kv{"emoji", jsonString(r.Emoji)})
		case ReactionCustomEmoji:
			pairs = append(pairs, kv{"document_id", jsonString(r.DocumentID)})
		}
		if len(r.Recent) > 0 {
			ctx.push()
			recents := make([][]byte, 0, len(r.Recent))
			for _, recent := range r.Recent {
				ctx.push()
				recents = append(recents, serializeObject(ctx, []kv{
					{"from", s.peerName(recent.Peer)},
					{"from_id", jsonString(recent.Peer.String())},
					{"date", jsonDate(recent.Date)},
				}))
				ctx.pop()
			}
			pairs = append(pairs, kv{"recent", serializeArray(ctx, recents)})
			ctx.pop()
		}
		list = append(list, serializeObject(ctx, pairs))
		ctx.pop()
	}
	s.pushBare("reactions", serializeArray(ctx, list))
	ctx.pop()
}

// creditsAmount is an amount of Telegram Stars or TON.
type creditsAmount struct {
	whole int64
	nano  int64
	ton   bool
}

func (c creditsAmount) isZero() bool { return c.whole == 0 && c.nano == 0 }
